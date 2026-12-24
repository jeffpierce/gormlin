package dagcontrol_test

import (
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A hold can close while QueryDAG checks its availability. Poll again only
// for that explicit conflict, within until's deadline. Return the matching
// observation instead of racing a second query against the next transition.
func (r *turnRig) untilState(id seam.OpaqueID, key string, state seam.DAGTaskState) seam.DAGTaskSnapshot {
	r.t.Helper()
	var matched seam.DAGTaskSnapshot
	r.until(fmt.Sprintf("task %s %s", key, state), func() bool {
		snapshot, err := r.store.QueryDAG(r.ctx, seam.DAGQuery{RunID: id})
		var conflict seam.TypedError
		if errors.As(err, &conflict) && conflict.Code == seam.CodeDAGConflict && conflict.UnderlyingCause.Type == "hold_changed" {
			return false
		}
		if err != nil || snapshot.Run == nil {
			r.t.Fatalf("read run: %v", err)
		}
		for _, task := range snapshot.Run.Tasks {
			if task.Spec.Key == key {
				matched = task
				return task.State == state
			}
		}
		r.t.Fatalf("no task %s", key)
		return false
	})
	return matched
}
