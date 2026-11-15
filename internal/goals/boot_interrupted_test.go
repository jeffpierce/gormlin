package goals

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Witnessed 2026-11-03: a goal paused at a clean quit came back with its job
// envelope relabeled interrupted while the goal said paused. Across the boot
// route (jobs sweep, then the goals pass) the goal body stays the one state:
// a paused goal stays paused and held; an active goal becomes blocked with
// the interrupted cause until Resume.
func TestBootKeepsPausedGoalAndInterruptsActiveGoal(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil, nil)
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	create := func(cmd, conversation string) seam.GoalReceipt {
		t.Helper()
		spec := seam.GoalSpec{Objective: "ship " + conversation, Steps: []seam.GoalStep{{Text: "one", Status: "pending"}},
			Target: seam.GoalTarget{StandingAgentID: "a1", Original: seam.ConversationCoordinate{ConversationID: seam.OpaqueID(conversation), StandingAgentID: "a1", HeadID: "h1"}}}
		r, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(cmd), Action: seam.GoalCreate, Spec: &spec}, operator)
		if err != nil {
			t.Fatalf("create %s: %v", cmd, err)
		}
		return r
	}
	paused, active := create("k1", "c1"), create("k2", "c2")
	if _, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k3", Action: seam.GoalPause,
		GoalID: paused.GoalID, GoalRevision: paused.Revision}, operator); err != nil {
		t.Fatal(err)
	}
	// Restart.
	if h, err = homes.Open(root, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Jobs.MarkInterrupted(); err != nil {
		t.Fatal(err)
	}
	if n, err := MarkInterruptedAtBoot(h.Jobs, nil); err != nil || n != 1 {
		t.Fatalf("goals interrupted = %d, %v", n, err)
	}
	store = NewStore(h, nil, nil)
	check := func(id seam.OpaqueID, state seam.GoalState, blocker string) {
		t.Helper()
		g, err := store.loadShared(id)
		if err != nil {
			t.Fatal(err)
		}
		gotBlocker := ""
		if g.body.Blocker != nil {
			gotBlocker = g.body.Blocker.Kind
		}
		if g.body.State != state || gotBlocker != blocker || g.job.State != jobState(state) || g.job.State == jobfiles.StateInterrupted {
			t.Fatalf("goal %s = state %s blocker %q envelope %s, want %s %q", id, g.body.State, gotBlocker, g.job.State, state, blocker)
		}
	}
	check(paused.GoalID, seam.GoalPaused, "")
	check(active.GoalID, seam.GoalBlocked, InterruptedBlockerKind)
	interrupted, err := store.loadShared(active.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	if interrupted.revision() != active.Revision+1 || interrupted.body.Specs[active.Revision-1].State != seam.GoalActive || interrupted.body.Specs[active.Revision].State != seam.GoalBlocked {
		t.Fatalf("interruption did not preserve active revision and append blocked revision: %+v", interrupted.body.Specs)
	}
	receipt := interrupted.body.Receipts[len(interrupted.body.Receipts)-1]
	if receipt.Actor != seam.GoalActorSystem || receipt.Revision != active.Revision+1 || receipt.CreatedAt != interrupted.body.Specs[active.Revision].CreatedAt {
		t.Fatalf("interruption receipt does not identify blocked revision: %+v", receipt)
	}
	if _, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k4", Action: seam.GoalResume,
		GoalID: active.GoalID, GoalRevision: active.Revision}, operator); err != nil {
		t.Fatalf("resume interrupted goal: %v", err)
	}
	check(active.GoalID, seam.GoalActive, "")
}
