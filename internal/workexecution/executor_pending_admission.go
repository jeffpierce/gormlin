package workexecution

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A pending admission is neither a new plan nor a durable replay. Recreate a
// capability for the original frozen command and let the two existing owners
// reconcile its exact operation before any queued or provider effect.
func (e *Executor) reconcilePendingAdmission(ctx context.Context, producer *conversation.WorkProducer, origin seam.OpaqueID, allowSend bool) (bool, error) {
	if !allowSend {
		return false, nil
	}
	command, err := e.store.ReadPendingWorkAdmission(ctx, producer, origin)
	if err != nil {
		return false, at("read_pending_work_admission", err)
	}
	if err := e.sendWork(ctx, producer, origin, command, pendingWorkSend); err != nil {
		return false, err
	}
	return true, nil
}
