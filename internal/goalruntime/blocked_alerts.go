package goalruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// BlockedGoalAlerts is the alerts source for goals that wait on the operator
// (see goals.Store.BlockedGoalAlerts): one event per block, derived from the
// goal files on every read.
func (r *Runtime) BlockedGoalAlerts(ctx context.Context) []seam.AlertEvent {
	if r == nil || r.store == nil {
		return nil
	}
	return r.store.BlockedGoalAlerts(ctx)
}
