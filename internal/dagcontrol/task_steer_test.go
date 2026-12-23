package dagcontrol_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const newWay = "Do it the new way."

func finishesNewWay() []reply {
	return []reply{{calls: []seam.ToolCall{complete("Did it the new way.")}}, {text: "Done."}}
}

// A forceful steer ends the running turn, whatever it waits for, and the same
// attempt goes on with the steer's text.
func TestForcefulSteerEndsTheTurnAndNotTheTask(t *testing.T) {
	never := make(chan struct{})
	command := reply{text: "Building now.", calls: []seam.ToolCall{call("run_command", `{}`)}}
	for name, c := range map[string]struct {
		first  []reply
		native bool
	}{
		"model stream":   {first: []reply{{calls: []seam.ToolCall{call("web_search", `{}`)}}, {wait: never}}},
		"command":        {first: []reply{command}},
		"native stream":  {first: []reply{{wait: never}}, native: true},
		"native command": {first: []reply{command}, native: true},
	} {
		t.Run(name, func(t *testing.T) {
			var options []rigOption
			rest := finishesNewWay()
			if c.native {
				options = append(options, nativeWorkers)
				rest = []reply{{text: "Done.", calls: rest[0].calls}}
			}
			s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": append(append([]reply{}, c.first...), rest...)}, options...)
			id := s.submit(seam.DAGTaskSpec{Key: "play"})
			s.until("the first turn to block", func() bool {
				s.provider.mu.Lock()
				defer s.provider.mu.Unlock()
				return len(s.provider.script["play"]) == len(rest) && (len(c.first[len(c.first)-1].calls) == 0 || s.commandRuns())
			})
			if c.native { // the parent of a native run answers with the same scripted agent
				s.agentSteersNative(id)
			} else {
				s.wantInterrupted(s.agentSteers(s.operation(id, "play"), "forceful", newWay))
			}
			task := s.untilState(id, "play", "completed")
			turns := wantTurns(t, s.turnRig, "play", 2)
			if !strings.Contains(turns[1].input, newWay) || strings.Contains(turns[1].input, stillOpen) || !tools.IsJobsWorker(turns[1].origin) || turns[1].conversation != turns[0].conversation {
				t.Fatalf("second turn = %+v", turns[1])
			}
			if name == "native command" && turns[1].session == "" {
				t.Fatal("the native worker lost its thread")
			}
			if len(task.Attempts) != 1 || task.Attempts[0].Turn != 2 {
				t.Fatalf("attempts = %+v", task.Attempts)
			}
			wantOneWake(t, s.turnRig, 1)
			log := s.logs.String()
			if !strings.Contains(log, "decision=interrupted_by_steer") || !strings.Contains(log, "interrupted_by=agent:prime:main") || strings.Contains(log, "operator stopped the turn") {
				t.Fatal("the turn is not recorded as interrupted by the agent's steer")
			}
			if len(c.first[len(c.first)-1].calls) > 0 {
				s.wantInterruptedCommandInChat(turns[0].conversation)
			}
		})
	}
}

// The interrupted turn is a turn, but neither limit ends the attempt on it.
func TestForcefulSteerAndTheTurnLimits(t *testing.T) {
	never := make(chan struct{})
	idle := reply{text: "Later."}
	t.Run("max_turns", func(t *testing.T) {
		for name, first := range map[string]reply{"cut": {wait: never}, "answered anyway": {text: "Later.", wait: never, deaf: true}} {
			t.Run(name, func(t *testing.T) {
				s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": append([]reply{first}, finishesNewWay()...)})
				id := s.submit(seam.DAGTaskSpec{Key: "play", MaxTurns: 1})
				s.until("the first turn", func() bool { return len(s.provider.seen("play")) == 1 })
				s.wantInterrupted(s.agentSteers(s.operation(id, "play"), "forceful", newWay))
				s.untilState(id, "play", "completed")
				if turns := wantTurns(t, s.turnRig, "play", 2); !strings.Contains(turns[1].input, newWay) {
					t.Fatalf("second turn = %+v", turns[1])
				}
			})
		}
	})
	t.Run("max_turns after it", func(t *testing.T) {
		s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": {{wait: never}, idle, {text: "Must not run."}}})
		id := s.submit(seam.DAGTaskSpec{Key: "play", MaxTurns: 1})
		s.until("the first turn", func() bool { return len(s.provider.seen("play")) == 1 })
		s.agentSteers(s.operation(id, "play"), "forceful", newWay)
		if task := s.untilState(id, "play", "failed"); task.Reason != "not_finished: max_turns" || task.Attempts[0].Turn != 2 {
			t.Fatalf("reason %q, turn %d", task.Reason, task.Attempts[0].Turn)
		}
		wantTurns(t, s.turnRig, "play", 2)
	})
	t.Run("no_progress", func(t *testing.T) {
		s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": {idle, idle, {wait: never}, idle, {text: "Must not run."}}})
		id := s.submit(seam.DAGTaskSpec{Key: "play"})
		// The parent still names the first turn's operation; the steer reaches the running one.
		first := s.operation(id, "play")
		s.until("the third turn", func() bool { return len(s.provider.seen("play")) == 3 })
		s.wantInterrupted(s.agentSteers(first, "forceful", newWay))
		task := s.untilState(id, "play", "failed")
		if turns := wantTurns(t, s.turnRig, "play", 4); task.Reason != "not_finished: no_progress" || !strings.Contains(turns[3].input, newWay) {
			t.Fatalf("reason %q, fourth turn %+v", task.Reason, turns[3])
		}
		for _, line := range strings.Split(s.logs.String(), "\n") {
			if strings.Contains(line, "decision=interrupted_by_steer") && !strings.Contains(line, "turns_without_progress=2 ") {
				t.Fatalf("the interrupted turn was counted: %s", line)
			}
		}
	})
	t.Run("no_progress around it", func(t *testing.T) {
		s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": {idle, {wait: never}, idle, idle, {text: "Must not run."}}})
		id := s.submit(seam.DAGTaskSpec{Key: "play"})
		first := s.operation(id, "play")
		s.until("the second turn", func() bool { return len(s.provider.seen("play")) == 2 })
		s.wantInterrupted(s.agentSteers(first, "forceful", newWay))
		s.untilState(id, "play", "failed")
		wantTurns(t, s.turnRig, "play", 4) // turns 1, 3 and 4 are the three
	})
}

func TestSteersBeforeTheNextTurnAreAllDeliveredInOrder(t *testing.T) {
	never := make(chan struct{})
	held := &heldTurns{}
	s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": append([]reply{{wait: never}}, finishesNewWay()...)}, func(r *turnRig) { r.turns = held })
	id := s.submit(seam.DAGTaskSpec{Key: "play"})
	s.until("the first turn", func() bool { return len(s.provider.seen("play")) == 1 })
	operation := s.operation(id, "play")
	s.wantInterrupted(s.agentSteers(operation, "forceful", "FIRST"))
	s.until("the gap between turns", held.wasAsked)
	if got := s.agentSteers(operation, "forceful", "SECOND"); got.Error != nil || got.Disposition != seam.LiveDispositionBetweenTurns {
		t.Fatalf("a steer between turns = %+v", got)
	}
	s.agentSteers(operation, "graceful", "THIRD")
	held.release()
	s.conversations.SignalTaskTurn()
	s.untilState(id, "play", "completed")
	input := wantTurns(t, s.turnRig, "play", 2)[1].input
	a, b, c := strings.Index(input, "FIRST"), strings.Index(input, "SECOND"), strings.Index(input, "THIRD")
	if a < 0 || b < a || c < b || strings.Contains(input, stillOpen) {
		t.Fatalf("second turn's input = %q", input)
	}
	wantOneWake(t, s.turnRig, 1)
}

// The steer's text is the next turn's, even when the running turn reaches a
// tool boundary between the queueing and the interrupt.
func TestTheInterruptedTurnDoesNotTakeTheSteerItself(t *testing.T) {
	release := make(chan struct{})
	s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": append([]reply{{calls: []seam.ToolCall{call("web_search", `{}`)}, wait: release}, {text: "Later."}}, finishesNewWay()...)})
	id := s.submit(seam.DAGTaskSpec{Key: "play"})
	s.until("the first turn", func() bool { return len(s.provider.seen("play")) == 1 })
	if _, err := s.conversations.SubmitInboxControl(s.ctx, seam.LiveControlBegin{CommandID: seam.NewOpaqueID(), Action: seam.LiveControlSteer, Mode: "forceful", Text: newWay,
		Actor: seam.LiveControlActor{PrincipalID: s.endpoint.PrincipalID, Endpoint: &s.endpoint}, Target: seam.LiveControlTarget{OperationID: s.operation(id, "play")}}); err != nil {
		t.Fatal(err)
	}
	close(release)
	s.untilState(id, "play", "completed")
	if turns := wantTurns(t, s.turnRig, "play", 2); !strings.Contains(turns[1].input, newWay) || strings.Contains(turns[1].input, stillOpen) {
		t.Fatalf("second turn = %+v", turns[1])
	}
}

// After task_complete no steer interrupts anything or starts a turn.
func TestSteerAfterTaskCompleteIsRefused(t *testing.T) {
	closing := make(chan struct{})
	s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": {{calls: []seam.ToolCall{complete("Did it.")}}, {text: "Done.", wait: closing}, {text: "Must not run."}}})
	id := s.submit(seam.DAGTaskSpec{Key: "play"})
	s.until("the closing message", func() bool {
		s.provider.mu.Lock()
		defer s.provider.mu.Unlock()
		return len(s.provider.script["play"]) == 1
	})
	operation := s.operation(id, "play")
	refused := func(mode, text, why string) {
		t.Helper()
		got := s.agentSteers(operation, mode, text)
		if got.Error == nil || got.Error.Cause != seam.CauseTaskOver || got.Error.PossibleControlEffect || !strings.Contains(got.Error.Message, why) {
			t.Fatalf("%s steer = %+v, error %+v", mode, got, got.Error)
		}
	}
	refused("forceful", "TOO LATE 1", "already called task_complete")
	refused("graceful", "TOO LATE 2", "already called task_complete")
	// One that lands in the same moment as the call cuts only the closing message.
	judged, err := s.store.JudgeTaskTurn(s.ctx, seam.ChildResultObservation{ChildWorkOriginID: s.provider.seen("play")[0].origin.Work.WorkOriginID, Outcome: seam.OutcomeCancelled,
		Source: seam.ChildResultSource{Kind: "provider_result", OperationID: operation}}, seam.TaskTurnFacts{SteeredBy: "agent:prime:main"})
	if err != nil || judged.Outcome != seam.OutcomeCompleted || judged.TaskTurn.Open {
		t.Fatalf("a finished task whose closing message was cut = %+v %v", judged, err)
	}
	close(closing)
	s.untilState(id, "play", "completed")
	wantOneWake(t, s.turnRig, 1)
	s.until("the parent's turn", func() bool { return strings.Contains(s.parentText(), "Did it.") })
	refused("forceful", "TOO LATE 3", "already called task_complete")
	refused("graceful", "TOO LATE 4", "already called task_complete")
	time.Sleep(100 * time.Millisecond)
	wantTurns(t, s.turnRig, "play", 1)
	wantOneWake(t, s.turnRig, 1)
}
