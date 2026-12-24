package dagcontrol_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// agentSteersNative steers a native worker. The parent chat runs on the same
// native route, so its scripted turn carries the call and its text at once.
func (s *steerRig) agentSteersNative(id seam.OpaqueID) {
	s.t.Helper()
	s.wantCut(s.agentSteers(s.operation(id, "play"), newWay))
}

// wantInterruptedCommandInChat checks that the cut turn's text and call are in
// the worker's chat and the call reads as not finished.
func (s *steerRig) wantInterruptedCommandInChat(conversation seam.OpaqueID) {
	s.t.Helper()
	transcript, err := s.conversations.LoadTranscript(s.ctx, conversation)
	if err != nil || len(transcript.Entries) != 2 {
		s.t.Fatalf("transcript: %v, %d entries", err, len(transcript.Entries))
	}
	first := transcript.Entries[0]
	text, called, failed := false, false, false
	for _, b := range first.Response.Blocks {
		text = text || strings.Contains(b.Text, "Building now.")
		called = called || b.ToolCall != nil && b.ToolCall.Name == "run_command"
		failed = failed || b.ToolResult != nil && b.ToolResult.IsError
	}
	if !text || !called || !failed {
		s.t.Fatalf("the interrupted turn in the chat: text %v, call %v, error result %v, outcome %q", text, called, failed, first.Outcome)
	}
}

// An open task_hold is withdrawn: the question is on the receipt, the worker
// gets the steer and nothing waits for a ruling any more.
func TestSteerWithdrawsAnOpenHold(t *testing.T) {
	s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": append([]reply{{calls: []seam.ToolCall{call("dag_hold", `{"question":"Red or blue?"}`)}}}, finishesNewWay()...)})
	id := s.submit(seam.DAGTaskSpec{Key: "play"})
	s.untilState(id, "play", "held")
	got := s.agentSteers(s.operation(id, "play"), newWay)
	s.wantCut(got)
	if h := got.Command.WithdrawnHold; h == nil || h.Question != "Red or blue?" || h.HoldID == "" {
		t.Fatalf("withdrawn hold = %+v", h)
	}
	s.untilState(id, "play", "completed")
	if turns := wantTurns(t, s.turnRig, "play", 2); !strings.Contains(turns[1].input, newWay) || strings.Contains(turns[1].input, "task_hold was answered") {
		t.Fatalf("second turn = %+v", turns[1])
	}
	ruling, err := s.store.RuleHold(s.ctx, seam.DAGHoldRulingCommand{Endpoint: s.endpoint, CommandID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), RunID: id, TaskID: s.task(id, "play").TaskID, HoldID: got.Command.WithdrawnHold.HoldID, Action: "reply", Reply: "Blue."})
	if err != nil || ruling.Applied {
		t.Fatalf("a ruling on a withdrawn hold = %+v %v", ruling, err)
	}
}

// The withdrawal does not wait for the turn to end: a hold left open between
// two turns would keep the steer's turn from starting.
func TestSteerWithdrawsAHoldAtOnce(t *testing.T) {
	s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": {{calls: []seam.ToolCall{call("dag_hold", `{"question":"Red or blue?"}`)}}}})
	id := s.submit(seam.DAGTaskSpec{Key: "play"})
	s.untilState(id, "play", "held")
	origin := s.provider.seen("play")[0].origin.Work.WorkOriginID
	steer, err := s.store.SteerTask(s.ctx, origin, "agent:prime:main")
	if err != nil || steer.Over != "" || steer.WithdrawnHold == nil {
		t.Fatalf("steer = %+v %v", steer, err)
	}
	ruling, err := s.store.RuleHold(s.ctx, seam.DAGHoldRulingCommand{Endpoint: s.endpoint, CommandID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), RunID: id, TaskID: s.task(id, "play").TaskID, HoldID: steer.WithdrawnHold.HoldID, Action: "reply", Reply: "Blue."})
	if err != nil || ruling.Applied || ruling.Disposition != "withdrawn" {
		t.Fatalf("ruling = %+v %v", ruling, err)
	}
	s.untilState(id, "play", "running")
}

func TestCancelAfterASteerEndsTheTask(t *testing.T) {
	never := make(chan struct{})
	for _, action := range []seam.DAGTaskAction{seam.DAGActionCancel, "stop_run"} {
		t.Run(string(action), func(t *testing.T) {
			held := &heldTurns{}
			s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": {{wait: never}, {text: "Must not run."}}}, func(r *turnRig) { r.turns = held })
			id := s.submit(seam.DAGTaskSpec{Key: "play"})
			s.until("the first turn", func() bool { return len(s.provider.seen("play")) == 1 })
			s.wantCut(s.agentSteers(s.operation(id, "play"), newWay))
			s.until("the gap between turns", held.wasAsked)
			command := seam.DAGTaskCommand{Endpoint: s.endpoint, CommandID: seam.NewOpaqueID(), Action: action, RunID: id}
			if action == seam.DAGActionCancel {
				command.TaskID = s.task(id, "play").TaskID
			}
			if _, err := s.service.ControlDAG(s.ctx, command); err != nil {
				t.Fatal(err)
			}
			s.untilState(id, "play", "cancelled")
			held.release()
			s.conversations.SignalTaskTurn()
			wantOneWake(t, s.turnRig, 1)
			// The text that no turn will carry is refused on its receipt.
			s.until("the steer to be refused", func() bool {
				return strings.Contains(s.logs.String(), "to_state=refused_no_effect reason=jobs_task_over")
			})
			time.Sleep(100 * time.Millisecond)
			wantTurns(t, s.turnRig, "play", 1)
		})
	}
}

// The person's correction belongs to the task too: once the task is over it is
// refused, and only what they type in the chat itself starts a turn there.
func TestTheOperatorsLateCorrectionStartsNoTurn(t *testing.T) {
	held := &heldTurns{}
	s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": {{wait: make(chan struct{})}, {text: "Answered."}}}, func(r *turnRig) { r.turns = held })
	id := s.submit(seam.DAGTaskSpec{Key: "play"})
	s.until("the first turn", func() bool { return len(s.provider.seen("play")) == 1 })
	steer := s.steers(s.operation(id, "play"), newWay)
	s.until("the gap between turns", held.wasAsked)
	if _, err := s.service.ControlDAG(s.ctx, seam.DAGTaskCommand{Endpoint: s.endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionCancel, RunID: id, TaskID: s.task(id, "play").TaskID}); err != nil {
		t.Fatal(err)
	}
	s.untilState(id, "play", "cancelled")
	held.release()
	s.conversations.SignalTaskTurn()
	s.until("the correction to be refused", func() bool {
		command, err := s.messages.ReadLiveControl(s.ctx, seam.LiveControlActor{PrincipalID: s.endpoint.PrincipalID, Endpoint: &s.endpoint}, steer)
		return err == nil && command.State == seam.LiveControlRefused && command.Result.Reason == seam.CauseTaskOver
	})
	s.steer("play", "Typed in the chat.")
	s.until("the ordinary turn", func() bool { return len(s.provider.seen("play")) == 2 })
	if turn := s.provider.seen("play")[1]; !strings.Contains(turn.input, "Typed in the chat.") || strings.Contains(turn.input, newWay) || tools.IsJobsWorker(turn.origin) {
		t.Fatalf("the turn after the task = %+v", turn)
	}
}

func TestSteerWaitsForAPausedGoal(t *testing.T) {
	never := make(chan struct{})
	s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": append([]reply{{wait: never}}, finishesNewWay()...)})
	goal := &goalStates{state: seam.GoalActive}
	s.store.SetGoalStateReader(goal)
	id := s.submit(seam.DAGTaskSpec{Key: "play"})
	s.until("the first turn", func() bool { return len(s.provider.seen("play")) == 1 })
	if tag, err := s.store.TagRunToGoal(s.ctx, seam.GoalRunTag{RunID: id, GoalID: "goal", GoalRevision: 1, PrincipalID: s.endpoint.PrincipalID, OperationID: "tagging"}); err != nil || !tag.Added {
		t.Fatalf("tag: %+v %v", tag, err)
	}
	operation := s.operation(id, "play")
	goal.set(seam.GoalPaused)
	s.wantCut(s.agentSteers(operation, newWay))
	s.until("the task to wait for its goal", func() bool { return s.task(id, "play").Reason == seam.CauseGoalNotActive })
	time.Sleep(100 * time.Millisecond)
	wantTurns(t, s.turnRig, "play", 1)
	goal.set(seam.GoalActive)
	if err := s.store.Reconcile(s.ctx, id); err != nil {
		t.Fatal(err)
	}
	s.untilState(id, "play", "completed")
	if turns := wantTurns(t, s.turnRig, "play", 2); !strings.Contains(turns[1].input, newWay) {
		t.Fatalf("second turn = %+v", turns[1])
	}
}

func TestSteerSurvivesARestart(t *testing.T) {
	if !ownProcess(t) {
		return
	}
	r, id := afterRestart(t, "cut", finishesNewWay())
	r.untilState(id, "play", "completed")
	turns := wantTurns(t, r, "play", 1)
	if !strings.Contains(turns[0].input, newWay) || strings.Contains(turns[0].input, stillOpen) || !tools.IsJobsWorker(turns[0].origin) {
		t.Fatalf("turn after the restart = %+v", turns[0])
	}
	wantOneWake(t, r, 1)
}

// The person's own Stop and Send now in the worker's chat end the attempt, as
// they did before; Send now's text then runs as an ordinary turn.
func TestOperatorStopAndSendNowInAWorkersChatKeepTheirMeaning(t *testing.T) {
	never := make(chan struct{})
	for _, act := range []string{"stop", "send now"} {
		t.Run(act, func(t *testing.T) {
			s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": {{wait: never}, {text: "Answered."}}})
			id := s.submit(seam.DAGTaskSpec{Key: "play"})
			s.until("the first turn", func() bool { return len(s.provider.seen("play")) == 1 })
			ctx := seam.WithCancelActor(s.ctx, seam.CancelActorOperator, "test")
			if act == "stop" {
				if _, err := s.messages.Cancel(ctx, s.operation(id, "play")); err != nil {
					t.Fatal(err)
				}
			} else {
				worker := s.worker("play")
				if _, err := s.messages.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: worker, ItemID: seam.NewOpaqueID(), Content: seam.TextContent("Now this."), Mode: "interrupt"}); err != nil {
					t.Fatal(err)
				}
			}
			s.untilState(id, "play", "cancelled")
			wantOneWake(t, s.turnRig, 1)
			if act == "stop" {
				wantTurns(t, s.turnRig, "play", 1)
				return
			}
			s.until("the ordinary turn", func() bool { return len(s.provider.seen("play")) == 2 })
			if turn := s.provider.seen("play")[1]; !strings.Contains(turn.input, "Now this.") || tools.IsJobsWorker(turn.origin) {
				t.Fatalf("the turn after Send now = %+v", turn)
			}
		})
	}
}
