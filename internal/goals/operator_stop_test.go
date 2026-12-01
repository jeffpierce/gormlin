package goals

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOperatorStopKeepsGoalActiveAndParksUntilCheckIn(t *testing.T) {
	s, _, created := providerWaitGoal(t)
	ctx := context.Background()
	d, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{
		GoalID: created.GoalID, BoundaryOperationID: "operator-stopped-turn", OperatorStop: true,
	})
	if err != nil || d.Outcome != seam.GoalBoundaryAwaitOperator || d.Reason != "operator_stop" || d.ContinuationCommand != "" {
		t.Fatalf("operator stop boundary: decision=%+v err=%v", d, err)
	}
	view, err := s.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", Limit: 1})
	if err != nil || len(view.Goals) != 1 || view.Goals[0].State != seam.GoalActive || view.Goals[0].Blocker != nil {
		t.Fatalf("operator stop changed goal lifecycle: goals=%+v err=%v", view.Goals, err)
	}
	g := goalState(t, s, created.GoalID)
	if wake, cause := childJobWake(g); wake || cause != "next_boundary_observes" {
		t.Fatal("operator-stopped goal was treated as waiting on child completion")
	}
	if next, ok, err := s.NextCheckIn(ctx, seam.GoalCheckInInterval); err != nil || !ok || next.Before(d.RecordedAt.Add(seam.GoalCheckInInterval)) {
		t.Fatalf("parked goal check-in: next=%v ok=%v err=%v", next, ok, err)
	}
}
