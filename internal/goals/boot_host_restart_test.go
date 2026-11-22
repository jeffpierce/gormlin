package goals

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Witnessed 2026-11-22 13:29 PT: the dying process recorded
// interrupted_by_host_shutdown and kept the goal active, then the next boot's
// MarkInterruptedAtBoot blocked it anyway ("Gormlin stopped while this goal
// was active.") and the goal waited for a human Resume. A host-shutdown cut
// goal stays active at boot; one an older build already blocked is restored.
func TestBootKeepsHostShutdownGoalActiveAndRestoresBlockedOne(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil, nil)
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	create := func(cmd, conversation string) seam.GoalReceipt {
		t.Helper()
		spec := seam.GoalSpec{Objective: "restart " + conversation, Steps: []seam.GoalStep{{Text: "one", Status: "pending"}},
			Target: seam.GoalTarget{StandingAgentID: "a1", Original: seam.ConversationCoordinate{ConversationID: seam.OpaqueID(conversation), StandingAgentID: "a1", HeadID: "h1"}}}
		r, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(cmd), Action: seam.GoalCreate, Spec: &spec}, operator)
		if err != nil {
			t.Fatalf("create %s: %v", cmd, err)
		}
		return r
	}
	cut := func(id seam.OpaqueID, blocked bool) {
		t.Helper()
		g, err := store.loadShared(id)
		if err != nil {
			t.Fatal(err)
		}
		g.body.Decisions = append(g.body.Decisions, seam.GoalContinuationDecision{
			DecisionID: seam.NewOpaqueID(), Outcome: seam.GoalBoundaryInterruptedByHostShutdown, RecordedAt: time.Now().UTC().Add(-time.Minute)})
		if blocked {
			blockInterrupted(g, interruptedCause)
		}
		job, err := g.encode()
		if err != nil {
			t.Fatal(err)
		}
		if err := h.Jobs.Write(job); err != nil {
			t.Fatal(err)
		}
	}
	keep, repair, plain := create("k1", "c1"), create("k2", "c2"), create("k3", "c3")
	cut(keep.GoalID, false)
	cut(repair.GoalID, true)
	// Restart.
	if h, err = homes.Open(root, nil); err != nil {
		t.Fatal(err)
	}
	if n, err := MarkInterruptedAtBoot(h.Jobs, PreviousExit{}, nil); err != nil || n != 0 {
		t.Fatalf("goals interrupted = %d, %v; want none (the plain goal's first crash resumes it)", n, err)
	}
	store = NewStore(h, nil, nil)
	check := func(id seam.OpaqueID, state seam.GoalState) {
		t.Helper()
		g, err := store.loadShared(id)
		if err != nil {
			t.Fatal(err)
		}
		if g.body.State != state || (state == seam.GoalActive && g.body.Blocker != nil) {
			t.Fatalf("goal %s = %s blocker %+v, want %s", id, g.body.State, g.body.Blocker, state)
		}
	}
	check(keep.GoalID, seam.GoalActive)
	check(repair.GoalID, seam.GoalActive)
	check(plain.GoalID, seam.GoalActive)
	for _, id := range []seam.OpaqueID{keep.GoalID, repair.GoalID, plain.GoalID} {
		g, err := store.loadShared(id)
		if err != nil {
			t.Fatal(err)
		}
		claim, owed := hostInterrupted(g, time.Now().UTC())
		if !owed || claim.Crash != (id == plain.GoalID) {
			t.Fatalf("goal %s is active but owed=%v crash=%v", id, owed, claim.Crash)
		}
	}
}
