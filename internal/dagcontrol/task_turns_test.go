package dagcontrol_test

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const stillOpen = "is still open: your last turn ended without task_complete."

// wantOneWake checks that the run's parent got exactly one result for the task.
func wantOneWake(t *testing.T, r *turnRig, count int) {
	t.Helper()
	r.until("the parent's results", func() bool { return len(r.wakes()) >= count })
	time.Sleep(100 * time.Millisecond) // a second wake would follow the first at once
	if got := r.wakes(); len(got) != count {
		t.Fatalf("the parent was woken %d times, want %d:\n%s", len(got), count, strings.Join(got, "\n"))
	}
}

func wantTurns(t *testing.T, r *turnRig, key string, count int) []turnSeen {
	t.Helper()
	turns := r.provider.seen(key)
	if len(turns) != count {
		t.Fatalf("task %s ran %d turns, want %d: %+v", key, len(turns), count, turns)
	}
	return turns
}

func TestWorkerThatStopsEarlyIsNudgedAndFinishes(t *testing.T) {
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {
		{text: "Continue playing next night."},
		{calls: []seam.ToolCall{call("web_search", `{}`)}},
		{calls: []seam.ToolCall{complete("Played all seven nights.")}},
		{text: "Done."},
	}})
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	task := r.untilState(id, "play", "completed")
	turns := wantTurns(t, r, "play", 2)
	if !strings.Contains(turns[0].input, "call task_complete with your report") {
		t.Fatalf("the brief does not say how the task ends: %q", turns[0].input)
	}
	if !strings.HasPrefix(turns[1].input, `Your task "Task play" `+stillOpen) || strings.Contains(turns[1].input, "BRIEF") || strings.Contains(turns[1].input, "This is turn") {
		t.Fatalf("second turn's input = %q", turns[1].input)
	}
	// The host's message is the task's own work, never the operator's.
	if o := turns[1].origin; o == nil || o.Kind != "work" || !tools.IsJobsWorker(o) || turns[1].conversation != turns[0].conversation || turns[1].model != turns[0].model {
		t.Fatalf("second turn = %+v, first = %+v", turns[1], turns[0])
	}
	transcript, err := r.conversations.LoadTranscript(r.ctx, turns[1].conversation)
	if err != nil || len(transcript.Entries) != 2 {
		t.Fatalf("transcript: %v, %d entries", err, len(transcript.Entries))
	}
	if p := transcript.Entries[1].Provenance; p == nil || p.Kind != seam.TranscriptSourceAutomated || p.ProducerKind != seam.DAGRunWorkProducerKind {
		t.Fatalf("the host's message is stored with provenance %+v", p)
	}
	if !slices.Contains(turns[0].tools, seam.TaskCompleteTool) {
		t.Fatalf("task_complete was not offered from the first request: %v", turns[0].tools)
	}
	if len(task.Attempts) != 1 || task.Attempts[0].Turn != 2 || task.Attempts[0].MaxTurns != 0 {
		t.Fatalf("attempts = %+v", task.Attempts)
	}
	wantOneWake(t, r, 1)
	r.until("the parent's turn", func() bool { return strings.Contains(r.parentText(), "Played all seven nights.") })
	for _, turn := range r.provider.seen("") {
		if slices.Contains(turn.tools, seam.TaskCompleteTool) {
			t.Fatal("task_complete was offered outside a Jobs worker")
		}
	}
}

func TestWorkerThatNeverFinishesEndsAfterThreeTurnsWithoutProgress(t *testing.T) {
	idle := reply{text: "Continue playing next night."}
	r := openTurnRig(t, t.TempDir(), map[string][]reply{
		"play": {idle, idle, {calls: []seam.ToolCall{call("web_search", `{}`)}}, idle, idle, {calls: []seam.ToolCall{call("missing", `{}`)}}, idle, idle, idle},
		"next": {idle},
	})
	id := r.submit(seam.DAGTaskSpec{Key: "play"}, seam.DAGTaskSpec{Key: "next", DependsOn: []string{"play"}})
	task := r.untilState(id, "play", "failed")
	// Turn 3 made progress, so the count starts again: turns 4 (a refused call), 5 and 6 are the three.
	wantTurns(t, r, "play", 6)
	if task.Reason != "not_finished: no_progress" || task.Attempts[0].Turn != 6 {
		t.Fatalf("reason %q, turn %d", task.Reason, task.Attempts[0].Turn)
	}
	wantOneWake(t, r, 1)
	r.until("the parent's turn", func() bool {
		return strings.Contains(r.parentText(), "3 turns in a row ended without a successful tool call")
	})
	if len(r.provider.seen("next")) != 0 || r.task(id, "next").State == "completed" {
		t.Fatal("a dependent started on unfinished work")
	}
}

func TestMaxTurns(t *testing.T) {
	work := reply{calls: []seam.ToolCall{call("web_search", `{}`)}}
	for name, limit := range map[string]int{"one": 1, "three": 3} {
		t.Run(name, func(t *testing.T) {
			r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {work, {text: "One."}, work, {text: "Two."}, work, {text: "Three."}, work, {text: "Four."}}})
			id := r.submit(seam.DAGTaskSpec{Key: "play", MaxTurns: limit})
			task := r.untilState(id, "play", "failed")
			turns := wantTurns(t, r, "play", limit)
			if task.Reason != "not_finished: max_turns" || task.Attempts[0].Turn != limit || task.Attempts[0].MaxTurns != limit {
				t.Fatalf("reason %q, attempt %+v", task.Reason, task.Attempts[0])
			}
			if limit == 3 && !strings.HasSuffix(turns[1].input, " This is turn 2 of 3.") {
				t.Fatalf("second turn's input = %q", turns[1].input)
			}
			wantOneWake(t, r, 1)
			r.until("the parent's turn", func() bool { return strings.Contains(r.parentText(), "without task_complete and max_turns is") })
		})
	}
}

// A worker often writes its full report first and is then nudged only for the
// call. The parent and the dependent still get that report, once, at the end.
func TestReportSurvivesWhenTheLeverIsCalledAlone(t *testing.T) {
	release := make(chan struct{})
	r := openTurnRig(t, t.TempDir(), map[string][]reply{
		"build": {
			{text: "FULL REPORT: branch x, commit y, all checks passed."},
			{calls: []seam.ToolCall{complete("First wording.")}, wait: release},
			{calls: []seam.ToolCall{complete("Built it.")}},
			{text: "Done."},
		},
		"use": {{calls: []seam.ToolCall{complete("Used it.")}}, {text: "Used."}},
	})
	id := r.submit(seam.DAGTaskSpec{Key: "build"}, seam.DAGTaskSpec{Key: "use", DependsOn: []string{"build"}})
	r.until("the second turn", func() bool { return len(r.provider.seen("build")) == 2 })
	if task := r.task(id, "build"); task.State != "running" || task.Attempts[0].Turn != 2 {
		t.Fatalf("between turns the task reads %s, turn %d", task.State, task.Attempts[0].Turn)
	}
	if r.task(id, "use").CurrentAttemptID != "" || len(r.wakes()) != 0 {
		t.Fatal("a dependent started, or the parent was woken, before task_complete")
	}
	close(release)
	r.untilState(id, "use", "completed")
	input := r.provider.seen("use")[0].input
	for _, want := range []string{"Built it.", "FULL REPORT: branch x, commit y, all checks passed."} {
		if !strings.Contains(input, want) {
			t.Fatalf("the dependent's input lacks %q:\n%s", want, input)
		}
		r.until("the parent to receive "+want, func() bool { return strings.Contains(r.parentText(), want) })
	}
	if strings.Contains(input, "First wording.") || strings.Count(input, "Built it.") != 1 {
		t.Fatalf("a replaced or repeated report reached the dependent:\n%s", input)
	}
	wantOneWake(t, r, 2)
}

func TestReviewerFinishesWithItsVerdict(t *testing.T) {
	r := openTurnRig(t, t.TempDir(), map[string][]reply{
		"build": {{calls: []seam.ToolCall{complete("Built it.")}}, {text: "Done."}},
		"check": {
			{calls: []seam.ToolCall{complete("Looks right.")}}, {text: "It looks right."},
			{calls: []seam.ToolCall{call("dag", `{"action":"log_verdict","decision":"accept","text":"Correct."}`)}}, {text: "Accepted."},
		},
	})
	id := r.submit(seam.DAGTaskSpec{Key: "build"}, seam.DAGTaskSpec{Key: "check", DependsOn: []string{"build"}, Reviews: "build"})
	task := r.untilState(id, "check", "completed")
	wantTurns(t, r, "check", 2) // task_complete without a verdict is refused; the verdict finishes
	if v := task.Attempts[0].Verdict; v == nil || v.Decision != "accept" {
		t.Fatalf("verdict = %+v", v)
	}
	r.until("the run to complete", func() bool { return r.run(id).State == "completed" })
}

func TestQueuedSteerTakesThePlaceOfTheNudge(t *testing.T) {
	release := make(chan struct{})
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {
		{text: "Stopping here.", wait: release},
		{calls: []seam.ToolCall{complete("Did it the new way.")}}, {text: "Done."},
	}})
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	r.until("the first turn", func() bool { return len(r.provider.seen("play")) == 1 })
	opened, err := r.conversations.ResumeConversation(r.ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: r.endpoint}, ConversationID: r.provider.seen("play")[0].conversation})
	if err != nil {
		t.Fatal(err)
	}
	worker := seam.AttachmentCoordinate{Endpoint: r.endpoint, AttachmentID: opened.Attachment.AttachmentID, AttachmentRevision: opened.Attachment.Revision, ConversationID: opened.Conversation.ConversationID}
	if _, err = r.messages.SubmitInbox(r.ctx, seam.InboxSubmit{AttachmentCoordinate: worker, ItemID: seam.NewOpaqueID(), Content: seam.TextContent("Do it the new way."), Mode: "accumulate"}); err != nil {
		t.Fatal(err)
	}
	close(release)
	r.untilState(id, "play", "completed")
	turns := wantTurns(t, r, "play", 2)
	if !strings.Contains(turns[1].input, "Do it the new way.") || strings.Contains(turns[1].input, stillOpen) || !tools.IsJobsWorker(turns[1].origin) {
		t.Fatalf("second turn = %+v", turns[1])
	}
	wantOneWake(t, r, 1)
}

// heldTurns keeps the work executor from starting a next turn until released.
type heldTurns struct {
	mu    sync.Mutex
	inner seam.TaskTurnOwner
	open  bool
	asked bool
}

func (h *heldTurns) JudgeTaskTurn(ctx context.Context, obs seam.ChildResultObservation, facts seam.TaskTurnFacts) (seam.ChildResultObservation, error) {
	return h.inner.JudgeTaskTurn(ctx, obs, facts)
}

func (h *heldTurns) NextTaskTurn(ctx context.Context, origin seam.OpaqueID) (string, string, error) {
	h.mu.Lock()
	h.asked = true
	open := h.open
	h.mu.Unlock()
	if !open {
		return "", "held_by_test", nil
	}
	return h.inner.NextTaskTurn(ctx, origin)
}

func (h *heldTurns) wasAsked() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.asked
}

func TestCancelBetweenTurnsEndsTheTask(t *testing.T) {
	for _, action := range []seam.DAGTaskAction{seam.DAGActionCancel, "stop_run"} {
		t.Run(string(action), func(t *testing.T) {
			held := &heldTurns{}
			r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {{text: "Later."}, {text: "Must not run."}}}, func(r *turnRig) { r.turns = held })
			id := r.submit(seam.DAGTaskSpec{Key: "play"})
			r.until("the gap between turns", held.wasAsked)
			command := seam.DAGTaskCommand{Endpoint: r.endpoint, CommandID: seam.NewOpaqueID(), Action: action, RunID: id}
			if action == seam.DAGActionCancel {
				command.TaskID = r.task(id, "play").TaskID
			}
			if _, err := r.service.ControlDAG(r.ctx, command); err != nil {
				t.Fatal(err)
			}
			r.untilState(id, "play", "cancelled")
			held.mu.Lock()
			held.open = true
			held.mu.Unlock()
			r.conversations.SignalTaskTurn()
			wantOneWake(t, r, 1)
			wantTurns(t, r, "play", 1)
		})
	}
}

// A turn the operator stopped while it ran, and that did not finish the task,
// is the cancel's outcome even when the worker answered before the stop landed.
func TestCancelDuringATurnIsNotFollowedByAnother(t *testing.T) {
	release := make(chan struct{})
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {{text: "Later.", wait: release}, {text: "Must not run."}}})
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	r.until("the first turn", func() bool { return len(r.provider.seen("play")) == 1 })
	if _, err := r.service.ControlDAG(r.ctx, seam.DAGTaskCommand{Endpoint: r.endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionCancel, RunID: id, TaskID: r.task(id, "play").TaskID}); err != nil {
		t.Fatal(err)
	}
	r.untilState(id, "play", "cancelled")
	wantOneWake(t, r, 1)
	wantTurns(t, r, "play", 1)
}

type goalStates struct {
	mu    sync.Mutex
	state seam.GoalState
}

func (g *goalStates) GoalLifecycleState(context.Context, seam.OpaqueID) (seam.GoalState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state, nil
}

func (g *goalStates) set(state seam.GoalState) {
	g.mu.Lock()
	g.state = state
	g.mu.Unlock()
}

func TestPausedGoalHoldsTheNextTurn(t *testing.T) {
	release := make(chan struct{})
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {{text: "Later.", wait: release}, {calls: []seam.ToolCall{complete("Finished after the pause.")}}, {text: "Done."}}})
	goal := &goalStates{state: seam.GoalActive}
	r.store.SetGoalStateReader(goal)
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	r.until("the first turn", func() bool { return len(r.provider.seen("play")) == 1 })
	if tag, err := r.store.TagRunToGoal(r.ctx, seam.GoalRunTag{RunID: id, GoalID: "goal", GoalRevision: 1, PrincipalID: r.endpoint.PrincipalID, OperationID: "tagging"}); err != nil || !tag.Added {
		t.Fatalf("tag: %+v %v", tag, err)
	}
	goal.set(seam.GoalPaused)
	close(release)
	r.until("the task to wait for its goal", func() bool { return r.task(id, "play").Reason == seam.CauseGoalNotActive })
	if task := r.task(id, "play"); task.State != "running" || !r.store.HasGoalHeldWork() {
		t.Fatalf("a waiting task reads %s", task.State)
	}
	time.Sleep(100 * time.Millisecond)
	wantTurns(t, r, "play", 1)
	goal.set(seam.GoalActive)
	if err := r.store.Reconcile(r.ctx, id); err != nil { // the pass a goal write causes
		t.Fatal(err)
	}
	r.untilState(id, "play", "completed")
	wantTurns(t, r, "play", 2)
	wantOneWake(t, r, 1)
}

func TestNativeWorkerContinuesInItsThread(t *testing.T) {
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {
		{text: "FULL REPORT from the native worker."},
		{text: "Done.", calls: []seam.ToolCall{complete("Native work finished.")}},
	}}, nativeWorkers)
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	r.untilState(id, "play", "completed")
	turns := wantTurns(t, r, "play", 2)
	if turns[1].conversation != turns[0].conversation || turns[0].session != "" || turns[1].session == "" || !slices.Contains(turns[0].tools, seam.TaskCompleteTool) || !strings.Contains(turns[1].input, stillOpen) {
		t.Fatalf("turns = %+v", turns)
	}
	r.until("the parent's report", func() bool {
		return strings.Contains(r.parentText(), "Native work finished.") && strings.Contains(r.parentText(), "FULL REPORT from the native worker.")
	})
	wantOneWake(t, r, 1)
}

const (
	restartRoot = "GORMLIN_TASK_TURN_RESTART_ROOT"
	restartWhen = "GORMLIN_TASK_TURN_RESTART_WHEN"
)

// stopDuringTask is the process that dies: between two turns, or in the second.
func stopDuringTask(root string) {
	t := &processTB{}
	held := &heldTurns{}
	block := make(chan struct{})
	r := openTurnRig(t, root, map[string][]reply{"play": {{text: "FULL REPORT before the restart."}, {text: "never", wait: block}}}, func(r *turnRig) { r.turns = held })
	r.submit(seam.DAGTaskSpec{Key: "play"})
	r.until("the gap between turns", func() bool {
		return held.wasAsked() && strings.Contains(r.logs.String(), "msg=conversation.child.wake_suppressed")
	})
	if os.Getenv(restartWhen) == "mid-turn" {
		held.mu.Lock()
		held.open = true
		held.mu.Unlock()
		r.conversations.SignalTaskTurn()
		r.until("the second turn", func() bool { return len(r.provider.seen("play")) == 2 })
	}
	if err := r.homes.Jobs.FlushActiveSet(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

// processTB fails the helper process the way a test would fail.
type processTB struct{ testing.TB }

func (*processTB) Helper()        {}
func (*processTB) Cleanup(func()) {}
func (*processTB) Error(args ...any) {
	println("helper error")
}
func (*processTB) Fatal(args ...any) {
	for _, a := range args {
		if err, ok := a.(error); ok {
			println(err.Error())
		}
	}
	os.Exit(3)
}
func (*processTB) Fatalf(format string, args ...any) {
	println(format)
	for _, a := range args {
		if s, ok := a.(string); ok {
			println(s)
		}
	}
	os.Exit(3)
}

func afterRestart(t *testing.T, when string, script []reply) (*turnRig, seam.OpaqueID) {
	t.Helper()
	root := t.TempDir()
	first := exec.Command(os.Args[0], "-test.run=^$")
	first.Env = append(os.Environ(), restartRoot+"="+root, restartWhen+"="+when)
	if out, err := first.CombinedOutput(); err != nil {
		t.Fatalf("first process: %v\n%s", err, out)
	}
	r := openTurnRig(t, root, map[string][]reply{"play": script})
	runs, _, err := r.store.ScanRuns(r.ctx, 0, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs after the restart: %v %+v", err, runs)
	}
	r.provider.mu.Lock()
	r.provider.keys[r.run(runs[0].RunID).Tasks[0].Attempts[0].Child.ConversationID] = "play"
	r.provider.keys[runs[0].Parent.ConversationID] = ""
	r.provider.mu.Unlock()
	r.parent.ConversationID = runs[0].Parent.ConversationID
	return r, runs[0].RunID
}

func TestRestartBetweenTurnsGoesOnWithOneNudge(t *testing.T) {
	r, id := afterRestart(t, "between", []reply{{calls: []seam.ToolCall{complete("Finished after the restart.")}}, {text: "Done."}})
	task := r.untilState(id, "play", "completed")
	turns := wantTurns(t, r, "play", 1)
	if !strings.Contains(turns[0].input, stillOpen) || len(task.Attempts) != 1 || task.Attempts[0].Turn != 2 {
		t.Fatalf("turn after the restart = %+v, attempts = %+v", turns[0], task.Attempts)
	}
	wantOneWake(t, r, 1)
	r.until("the parent's report", func() bool {
		return strings.Contains(r.parentText(), "Finished after the restart.") && strings.Contains(r.parentText(), "FULL REPORT before the restart.")
	})
	if n := strings.Count(r.logs.String(), "msg=conversation.child.task_resumed"); n != 1 {
		t.Fatalf("the task was resumed %d times", n)
	}
}

func TestRestartInsideALaterTurnStaysInterrupted(t *testing.T) {
	r, id := afterRestart(t, "mid-turn", []reply{{text: "Must not run."}})
	r.untilState(id, "play", "interrupted")
	time.Sleep(100 * time.Millisecond)
	wantTurns(t, r, "play", 0)
}
