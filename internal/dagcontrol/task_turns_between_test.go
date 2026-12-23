package dagcontrol_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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

func (h *heldTurns) NextTaskTurn(ctx context.Context, origin seam.OpaqueID) (seam.NextTaskTurn, error) {
	h.mu.Lock()
	h.asked = true
	open := h.open
	h.mu.Unlock()
	if !open {
		return seam.NextTaskTurn{Wait: "held_by_test"}, nil
	}
	return h.inner.NextTaskTurn(ctx, origin)
}

func (h *heldTurns) release() {
	h.mu.Lock()
	h.open = true
	h.mu.Unlock()
}

func (h *heldTurns) hold() {
	h.mu.Lock()
	h.open, h.asked = false, false
	h.mu.Unlock()
}

func (h *heldTurns) wasAsked() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.asked
}

// Between two turns no turn runs and the last one completed; the task still
// reads as running and nothing that depends on it starts.
func TestDependentWaitsBetweenTurns(t *testing.T) {
	held := &heldTurns{}
	r := openTurnRig(t, t.TempDir(), map[string][]reply{
		"build": {{text: "Later."}, {calls: []seam.ToolCall{complete("Built it.")}}, {text: "Done."}},
		"use":   {{calls: []seam.ToolCall{complete("Used it.")}}, {text: "Done."}},
	}, func(r *turnRig) { r.turns = held })
	id := r.submit(seam.DAGTaskSpec{Key: "build"}, seam.DAGTaskSpec{Key: "use", DependsOn: []string{"build"}})
	r.until("the ended turn on the run", func() bool {
		task := r.task(id, "build")
		return held.wasAsked() && len(task.Attempts) == 1 && len(task.Attempts[0].Results) == 1 && r.store.Reconcile(r.ctx, id) == nil
	})
	if task := r.task(id, "build"); task.State != "running" || task.EffectiveResultID != "" || task.Attempts[0].Turn != 2 || !task.Attempts[0].Results[0].Open {
		t.Fatalf("between turns: %s, result %q, attempt %+v", task.State, task.EffectiveResultID, task.Attempts[0])
	}
	if use := r.task(id, "use"); use.State != "pending" || len(use.Attempts) != 0 || len(r.wakes()) != 0 {
		t.Fatalf("the dependent is %s and the parent was woken %d times", use.State, len(r.wakes()))
	}
	held.release()
	r.conversations.SignalTaskTurn()
	r.untilState(id, "use", "completed")
	wantTurns(t, r, "build", 2)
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
			held.release()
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
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {{text: "Later.", wait: release, deaf: true}, {text: "Must not run."}}})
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
