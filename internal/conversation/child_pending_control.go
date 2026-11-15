package conversation

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A control registration is a logical owner, not a mutex held across the
// operation. It excludes a new pending capture for this exact profile/origin;
// nested controls may coexist. Callers propagate a retryable conflict rather
// than wait inside a potentially reentrant callback.
func beginPendingSensitiveChildControl(root string, origin seam.OpaqueID) (func(), error) {
	if root == "" || origin == "" {
		return nil, pendingCaptureConflict()
	}
	key := pendingCaptureMapKey(root, origin)
	childCapturePending.Lock()
	if childCapturePending.origins[key] != nil {
		childCapturePending.Unlock()
		return nil, pendingCaptureConflict()
	}
	childCapturePending.controls[key]++
	childCapturePending.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			childCapturePending.Lock()
			childCapturePending.controls[key]--
			if childCapturePending.controls[key] == 0 {
				delete(childCapturePending.controls, key)
			}
			childCapturePending.Unlock()
		})
	}, nil
}

func pendingChildControlConflict() error {
	return journalError(seam.CodeRouteUnavailable, "child_control_settling", "A child control is still settling. Retry the result after the control finishes.")
}
