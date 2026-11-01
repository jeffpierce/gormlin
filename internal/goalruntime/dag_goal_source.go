package goalruntime

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) GoalExecutionForDAGWorkOrigin(ctx context.Context, runID, origin seam.OpaqueID) (seam.GoalExecutionCaptureReply, error) {
	return r.store.GoalExecutionForDAGWorkOrigin(ctx, runID, origin)
}

func (r *Runtime) GoalExecutionForChildOrigin(ctx context.Context, parentResource, origin seam.OpaqueID) (seam.GoalExecutionCaptureReply, error) {
	return r.store.GoalExecutionForChildOrigin(ctx, parentResource, origin)
}

func (r *Runtime) RecordGoalChildOriginOutcomeUnnotified(ctx context.Context, goal, origin seam.OpaqueID, state string, at time.Time) error {
	return r.store.RecordGoalChildOriginOutcome(ctx, goal, origin, state, at)
}

func (r *Runtime) NotifyGoalAccountingChange(ctx context.Context, goal seam.OpaqueID) {
	r.notifyAccountingChange(ctx, goal)
}
