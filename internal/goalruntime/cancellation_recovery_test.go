package goalruntime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type cancellationRecoveryReader struct{}

func (cancellationRecoveryReader) ReadGoalOperationState(_ context.Context, _ seam.OpaqueID, op seam.OpaqueID) (seam.GoalOperationState, error) {
	switch op {
	case "terminal":
		return seam.GoalOperationState{Known: true, Terminal: true, State: "completed"}, nil
	case "unreadable":
		return seam.GoalOperationState{}, errors.New("synthetic transcript read failure")
	default:
		return seam.GoalOperationState{}, nil
	}
}

func TestStaleCancellationRecoveryPreservesUnconfirmedObservation(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := New(goals.NewStore(h, originalTarget{}, nil), nil)
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	spec := seam.GoalSpec{Objective: "cancellation recovery", Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	created, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	prior := "Cancellation returned not_found; the exact operation was unavailable and cancellation was not confirmed."
	// The previous process recorded these; its clock ran a minute ahead of the next boot's, which must not matter.
	ahead := time.Now().UTC().Add(time.Minute)
	for _, c := range []seam.GoalCancellationObservation{
		{OperationID: "not-found", State: "dispatch_pending", Cause: prior, ObservedAt: ahead},
		{OperationID: "pending", State: "dispatch_pending", ObservedAt: ahead},
		{OperationID: "requested", State: "requested", ObservedAt: ahead},
		{OperationID: "terminal", State: "requested", ObservedAt: ahead},
		{OperationID: "unreadable", State: "dispatch_pending", Cause: "original evidence", ObservedAt: ahead},
	} {
		c.GoalID = created.GoalID
		if err := r.RecordGoalCancellation(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	// Restart: the next process records its own pending Stop, with an earlier clock reading.
	r = New(goals.NewStore(h, originalTarget{}, nil), nil)
	recent := seam.GoalCancellationObservation{GoalID: created.GoalID, OperationID: "recent", State: "dispatch_pending", ObservedAt: ahead.Add(-2 * time.Minute)}
	if err := r.RecordGoalCancellation(ctx, recent); err != nil {
		t.Fatal(err)
	}
	r.SetGoalOperationStateReader(cancellationRecoveryReader{})
	if err := r.SettleStaleCancellations(ctx, "p1", nil); err == nil || !strings.Contains(err.Error(), "synthetic transcript read failure") {
		t.Fatalf("recovery error = %v", err)
	}
	// Read through a new store to verify the retained goal-file projection.
	reopened := New(goals.NewStore(h, originalTarget{}, nil), nil)
	page, err := reopened.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("readback = %+v, %v", page, err)
	}
	got := make(map[seam.OpaqueID]seam.GoalCancellationObservation)
	for _, c := range page.Goals[0].Cancellations {
		got[c.OperationID] = c
	}
	for _, id := range []seam.OpaqueID{"not-found", "pending", "requested"} {
		c := got[id]
		if c.State != "interrupted" || !strings.Contains(c.Cause, "not confirmed before the process ended") || strings.Contains(c.Cause, "before the cancel was dispatched") {
			t.Errorf("%s: %+v", id, c)
		}
	}
	if !strings.Contains(got["not-found"].Cause, prior) {
		t.Errorf("not_found evidence lost: %+v", got["not-found"])
	}
	if c := got["terminal"]; c.State != "already_terminal" || c.Cause != "completed" {
		t.Errorf("terminal evidence: %+v", c)
	}
	if c := got["unreadable"]; c.State != "dispatch_pending" || c.Cause != "original evidence" {
		t.Errorf("unreadable evidence: %+v", c)
	}
	if c := got["recent"]; c.State != "dispatch_pending" {
		t.Errorf("newer observation: %+v", c)
	}
}
