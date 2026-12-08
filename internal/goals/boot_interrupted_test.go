package goals

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Witnessed 2026-11-03: a goal paused at a clean quit came back with its job
// envelope relabeled interrupted while the goal said paused. Across the boot
// route (jobs sweep, then the goals pass) the goal body stays the one state:
// a paused goal stays paused and held. Jeff ruled 2026-11-22 that a goal cut
// by a crash resumes once, then blocks: the first crash keeps it active and
// owed one continuation (still owed at a later boot until taken), and a crash
// after that resume was used blocks it with the interrupted kind until Resume.
func TestBootKeepsPausedGoalAndInterruptsActiveGoal(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h, err := homestest.Open(t, root, nil)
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
	if h, err = homestest.Open(t, root, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Jobs.MarkInterrupted(); err != nil {
		t.Fatal(err)
	}
	for boot := 1; boot <= 2; boot++ {
		if n, err := MarkInterruptedAtBoot(h, PreviousExit{}, nil); err != nil || n != 0 {
			t.Fatalf("boot %d: goals interrupted = %d, %v; want the first crash resumed", boot, n, err)
		}
	}
	store = NewStore(h, nil, nil)
	resumed, err := store.load(active.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	if claim, owed := hostInterrupted(resumed, store.BootEpoch()); resumed.body.State != seam.GoalActive || !owed || !claim.Crash || resumed.body.CrashResume.Count != 1 {
		t.Fatalf("first crash: state %s owed %v crash %v record %+v", resumed.body.State, owed, claim.Crash, resumed.body.CrashResume)
	}
	// The owed continuation is taken (any decision after it), then Gormlin crashes again.
	resumed.body.Decisions = append(resumed.body.Decisions, seam.GoalContinuationDecision{DecisionID: seam.NewOpaqueID(),
		Outcome: seam.GoalBoundaryContinueReady, Reason: seam.GoalBoundaryReasonCrashRestart, RecordedAt: time.Now().UTC().Add(time.Millisecond)})
	if err := store.save(resumed); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if h, err = homestest.Open(t, root, nil); err != nil {
		t.Fatal(err)
	}
	if n, err := MarkInterruptedAtBoot(h, PreviousExit{}, nil); err != nil || n != 1 {
		t.Fatalf("second crash: goals interrupted = %d, %v", n, err)
	}
	store = NewStore(h, nil, nil)
	check := func(id seam.OpaqueID, state seam.GoalState, blocker string) {
		t.Helper()
		g, err := store.load(id)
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
	interrupted, err := store.load(active.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	if interrupted.body.Blocker.Cause != crashRepeatCause || interrupted.body.CrashResume.Count != 1 {
		t.Fatalf("second crash blocker %+v record %+v", interrupted.body.Blocker, interrupted.body.CrashResume)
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
