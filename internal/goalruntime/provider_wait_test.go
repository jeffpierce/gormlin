package goalruntime

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A goal waiting out a provider failure is not checked in on before its
// backoff, is retried by the same loop once it is over (one continuation,
// reason provider_retry), and is left alone once paused.
func TestGoalWaitingOnProviderIsRetriedAfterItsBackoff(t *testing.T) {
	r, c, _, goal, _, coord := childWakeRetryFixture(t)
	ctx := context.Background()
	pending := func() int {
		t.Helper()
		page, err := c.ReadPendingWakes(ctx, coord.StandingAgentID, coord.ConversationID, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(page.Wakes)
	}
	fail := &seam.GoalTurnFailure{Code: seam.CodeProviderRejected, Cause: "Anthropic was overloaded (overloaded_error)", Transient: true}
	observe := func(op seam.OpaqueID, ago time.Duration) {
		t.Helper()
		d, err := r.store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goal.GoalID, BoundaryOperationID: op, TurnFailure: fail, ObservedAt: time.Now().Add(-ago)})
		if err != nil || d.Outcome != seam.GoalBoundaryAwaitProvider {
			t.Fatalf("transient failure: %+v %v", d, err)
		}
	}
	observe("op1", 10*time.Second)
	if started, err := r.CheckInOnParkedGoals(ctx, ctx, c, time.Hour, syntheticChildRoute); err != nil || started != 0 || pending() != 0 {
		t.Fatalf("retried inside the 30 s backoff: started=%d wakes=%d err=%v", started, pending(), err)
	}
	observe("op2", 31*time.Second)
	if _, err := r.store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause", Action: seam.GoalPause, GoalID: goal.GoalID},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if started, err := r.CheckInOnParkedGoals(ctx, ctx, c, time.Hour, syntheticChildRoute); err != nil || started != 0 || pending() != 0 {
		t.Fatalf("a paused goal was retried: started=%d wakes=%d err=%v", started, pending(), err)
	}
}

func TestGoalWaitingOnProviderStartsOneRetryWhenDue(t *testing.T) {
	r, c, _, goal, _, coord := childWakeRetryFixture(t)
	ctx := context.Background()
	fail := &seam.GoalTurnFailure{Code: seam.CodeProviderRejected, Cause: "Anthropic was overloaded (overloaded_error)", Transient: true}
	if d, err := r.store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goal.GoalID, BoundaryOperationID: "op1", TurnFailure: fail, ObservedAt: time.Now().Add(-31 * time.Second)}); err != nil || d.Outcome != seam.GoalBoundaryAwaitProvider {
		t.Fatalf("transient failure: %+v %v", d, err)
	}
	for i := 0; i < 2; i++ {
		started, err := r.CheckInOnParkedGoals(ctx, ctx, c, time.Hour, syntheticChildRoute)
		want := 1 - i
		if err != nil || started != want {
			t.Fatalf("pass %d: started=%d want %d err=%v", i, started, want, err)
		}
	}
	page, err := c.ReadPendingWakes(ctx, coord.StandingAgentID, coord.ConversationID, 0, 10)
	if err != nil || len(page.Wakes) != 1 {
		t.Fatalf("wakes: %d %v", len(page.Wakes), err)
	}
	read, err := r.ReadGoal(ctx, seam.GoalReadQuery{GoalID: goal.GoalID, PrincipalID: "p", Limit: 1})
	if err != nil || len(read.Goals) != 1 {
		t.Fatalf("read goal: %v", err)
	}
	view := read.Goals[0]
	last := view.Continuations[len(view.Continuations)-1]
	if view.State != seam.GoalActive || last.Outcome != seam.GoalBoundaryContinueReady || last.Reason != seam.GoalBoundaryReasonProviderRetry {
		t.Fatalf("after retry: state=%s outcome=%s reason=%s", view.State, last.Outcome, last.Reason)
	}
}
