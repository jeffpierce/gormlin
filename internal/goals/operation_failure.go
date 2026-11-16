package goals

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecordOperationContinuationFailure keeps a failed automatic continuation
// visible without changing the accepted operation or its original outcome.
func (s *Store) RecordOperationContinuationFailure(ctx context.Context, goalID, operation seam.OpaqueID, cause string) error {
	if goalID == "" || operation == "" || cause == "" {
		return fmt.Errorf("goals: exact goal operation and continuation failure required")
	}
	blocked := false
	var revision uint64
	err := s.mutate(goalID, func(g *goal) error {
		if snap, ok := s.ops.snapshots[operation]; !ok || snap.GoalID != goalID || snap.WorkRole != "primary" {
			return fmt.Errorf("goals: continuation failure operation has no exact primary goal snapshot")
		}
		for _, r := range g.body.Receipts {
			if r.SourceOperation == operation && r.Action == seam.GoalBoundaryAction {
				return errNothingToSave
			}
		}
		if g.body.State != seam.GoalActive {
			return errNothingToSave
		}
		at := time.Now().UTC()
		obs := seam.GoalContinuationObservation{GoalID: goalID, GoalRevision: g.revision(), BoundaryOperationID: operation, ObservedAt: at}
		recordBoundaryState(g, obs, seam.GoalContinuationDecision{GoalID: goalID, GoalRevision: g.revision(), RecordedAt: at},
			seam.GoalBlocked, &seam.GoalBlocker{Kind: "continuation_failed", Cause: cause})
		blocked, revision = true, g.revision()
		return nil
	})
	if err != nil && err != errNothingToSave {
		return err
	}
	if blocked {
		logGoalLine(s.log, "goal operation continuation failed", seam.GoalActive, seam.GoalBlocked, "goal_id", goalID, "goal_revision", revision,
			"boundary_operation_id", operation, "from_state", seam.GoalActive, "state", seam.GoalBlocked,
			"blocker_kind", "continuation_failed", "blocker_cause", cause, "effect", "goal blocked until the operator resumes it")
	}
	return nil
}
