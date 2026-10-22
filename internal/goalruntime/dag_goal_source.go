package goalruntime

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) GoalExecutionForDAGWorkOrigin(ctx context.Context, runID, origin seam.OpaqueID) (seam.GoalExecutionCaptureReply, error) {
	return r.store.GoalExecutionForDAGWorkOrigin(ctx, runID, origin)
}

func (r *Runtime) RecordGoalChildOriginOutcomeTx(ctx context.Context, tx *ledger.WriteTx, goal, origin seam.OpaqueID, state string, at time.Time) error {
	return r.store.RecordGoalChildOriginOutcomeTx(ctx, tx, goal, origin, state, at)
}

func (r *Runtime) NotifyGoalAccountingChange(ctx context.Context, goal seam.OpaqueID) {
	r.notifyAccountingChange(ctx, goal)
}
