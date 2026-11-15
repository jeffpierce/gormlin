package goalruntime

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) SettleUnenrolledGoalChild(ctx context.Context, expected seam.GoalExecutionSnapshot, origin seam.OpaqueID) error {
	if err := r.store.SettleUnenrolledGoalChild(ctx, expected, origin); err != nil {
		return err
	}
	r.NotifyGoalAccountingChange(ctx, expected.GoalID)
	return nil
}

func (r *Runtime) ActivateGoalChild(ctx context.Context, expected seam.GoalExecutionSnapshot, origin seam.OpaqueID, publish func() error) error {
	return r.store.ActivateGoalChild(ctx, expected, origin, publish)
}
