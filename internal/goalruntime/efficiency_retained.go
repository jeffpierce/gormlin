package goalruntime

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadRetainedEfficiencyGoal permits exact acceptance authorization for a
// saved goal after archive without adding archived items to active lists.
func (r *Runtime) ReadRetainedEfficiencyGoal(ctx context.Context, principal, goal seam.OpaqueID) (seam.GoalView, error) {
	if r == nil || r.store == nil {
		return seam.GoalView{}, fmt.Errorf("goal runtime is unavailable")
	}
	return r.store.ReadRetainedEfficiencyGoal(ctx, principal, goal)
}
