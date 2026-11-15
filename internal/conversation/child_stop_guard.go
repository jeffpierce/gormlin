package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The scope takes lifecycle ownership first. The returned check takes only its
// short revision fence after the work boundary, and must not perform I/O.
func acquireChildControlGuard(ctx context.Context, guard ChildControlGuard) (func() (func(), error), func(), error) {
	if guard == nil {
		return nil, nil, nil
	}
	check, release, err := guard(ctx)
	if err == nil && (check == nil || release == nil) {
		err = admissionProtocol("child_control_guard_missing", "The child control authority cannot be verified.")
	}
	return check, release, err
}

func checkChildControlGuard(ctx context.Context, origin seam.OpaqueID, guard ChildControlGuard) error {
	if guard == nil {
		return nil
	}
	check, release, err := acquireChildControlGuard(ctx, guard)
	if release != nil {
		defer release()
	}
	if err != nil {
		return err
	}
	b := workAdmissionBoundaryFor(origin)
	b.mu.Lock()
	defer b.mu.Unlock()
	if check == nil {
		return admissionProtocol("child_control_guard_missing", "The child control authority cannot be verified.")
	}
	unlock, err := check()
	if unlock != nil {
		defer unlock()
	}
	if err == nil && unlock == nil {
		return admissionProtocol("child_control_guard_missing", "The child control revision is unavailable.")
	}
	if err == nil && b.pending != nil {
		return unsettledWorkAdmission(b.pending.operation, admissionProtocol("child_control_pending", "The child admission is still settling."))
	}
	return err
}
