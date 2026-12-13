package goalruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) AttributeWokenChildUsage(ctx context.Context, snapshot seam.GoalExecutionSnapshot, attempt seam.OpaqueID) error {
	return r.store.AttributeWokenChildUsage(ctx, snapshot, attempt)
}

var _ seam.GoalWokenChildUsageWriter = (*Runtime)(nil)
