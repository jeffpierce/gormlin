package goalruntime

import (
	"context"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Witnessed 2026-11-02 23:52: a resumed goal's continuation operation reported
// progress and completed the goal, then its next model request was refused
// because attributing that attempt at the operation's captured revision failed.
// Usage of the operation that completed the goal is still that goal's usage.
func TestUsageAfterCompleteInSameOperationIsMembership(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	agent := seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "p1", SourceOperationID: "op1"}
	spec := seam.GoalSpec{Objective: "ship", Steps: []seam.GoalStep{{Text: "one", Status: "pending"}},
		Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	rt := New(goals.NewStore(h, nil, nil), nil)
	apply := func(c seam.GoalCommand, caller seam.GoalCommandContext) seam.GoalReceipt {
		t.Helper()
		c.SchemaVersion = seam.SchemaGoalsApply
		r, err := rt.ApplyGoal(ctx, c, caller)
		if err != nil {
			t.Fatalf("%s: %v", c.Action, err)
		}
		return r
	}
	created := apply(seam.GoalCommand{CommandID: "k1", Action: seam.GoalCreate, Spec: &spec}, operator)
	paused := apply(seam.GoalCommand{CommandID: "k2", Action: seam.GoalPause, GoalID: created.GoalID, GoalRevision: created.Revision}, operator)
	// Restart: the boot route (jobs sweep, goals pass) runs, and a new Store reads the home.
	if h, err = homestest.Open(t, root, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Jobs.MarkInterrupted(); err != nil {
		t.Fatal(err)
	}
	if _, err := goals.MarkInterruptedAtBoot(h, goals.PreviousExit{}, nil); err != nil {
		t.Fatal(err)
	}
	rt = New(goals.NewStore(h, nil, nil), nil)
	resumed := apply(seam.GoalCommand{CommandID: "k3", Action: seam.GoalResume, GoalID: created.GoalID, GoalRevision: paused.Revision}, operator)
	rev := resumed.Revision
	attribute := func(attempt seam.OpaqueID, when string) {
		t.Helper()
		if err := rt.AttributeUsageAttempt(ctx, created.GoalID, rev, attempt, "primary"); err != nil {
			t.Fatalf("attempt %s %s: %v", attempt, when, err)
		}
	}
	attribute("att1", "before progress")
	progressed := apply(seam.GoalCommand{CommandID: "k4", Action: seam.GoalProgressAction, GoalID: created.GoalID, GoalRevision: rev,
		Progress: &seam.GoalProgress{Summary: "did it", StepUpdates: []seam.GoalStepUpdate{{Step: 1, Status: seam.GoalStepDone}}}}, agent)
	attribute("att2", "after progress")
	apply(seam.GoalCommand{CommandID: "k5", Action: seam.GoalComplete, GoalID: created.GoalID, GoalRevision: progressed.Revision,
		Completion: &seam.GoalCompletion{Summary: "shipped"}}, agent)
	// The completion accounting observer reads the goal file right after
	// completion while the operation's next request saves its membership.
	stop, observed := make(chan struct{}), make(chan error, 1)
	go func() {
		defer close(observed)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := rt.ObserveGoalAccountingChange(ctx, "p1", created.GoalID); err != nil {
				observed <- err
				return
			}
		}
	}()
	for i := 3; i < 200; i++ {
		attribute(seam.OpaqueID(fmt.Sprintf("att%d", i)), "after complete")
	}
	close(stop)
	if err := <-observed; err != nil {
		t.Fatalf("accounting observer: %v", err)
	}
	page, err := rt.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("read: %v %v", err, page.Goals)
	}
	got := map[seam.OpaqueID]uint64{}
	for _, m := range page.Goals[0].UsageMemberships {
		got[m.AttemptID] = m.GoalRevision
	}
	if len(got) != 199 || got["att1"] != rev || got["att2"] != rev || got["att199"] != rev {
		t.Fatalf("memberships %d, want att1..att199 at revision %d", len(got), rev)
	}
}
