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

func (s *Store) checkChildControlGuard(ctx context.Context, origin seam.OpaqueID, guard ChildControlGuard) error {
	if guard == nil {
		return nil
	}
	for {
		check, release, err := acquireChildControlGuard(ctx, guard)
		if err != nil {
			if release != nil {
				release()
			}
			return err
		}
		b := workAdmissionBoundaryFor(origin)
		b.mu.Lock()
		if check == nil {
			b.mu.Unlock()
			if release != nil {
				release()
			}
			return admissionProtocol("child_control_guard_missing", "The child control authority cannot be verified.")
		}
		unlock, err := check()
		if err != nil || unlock == nil {
			b.mu.Unlock()
			if unlock != nil {
				unlock()
			}
			if release != nil {
				release()
			}
			if err != nil {
				return err
			}
			return admissionProtocol("child_control_guard_missing", "The child control revision is unavailable.")
		}
		if b.pending != nil {
			changed, operation, ceiling := b.changed, b.pending.operation, b.controlWaitCeiling
			b.mu.Unlock()
			unlock()
			if release != nil {
				release()
			}
			childLog(s).Info("conversation.child.control_wait", "receipt", true, "module", "conversation",
				"work_origin_id", origin, "pending_operation_id", operation, "cause_type", "child_control_pending")
			if err := waitForWorkAdmissionChange(ctx, changed, origin, operation, ceiling, childLog(s)); err != nil {
				return err
			}
			continue
		}
		b.mu.Unlock()
		unlock()
		if release != nil {
			release()
		}
		return nil
	}
}
