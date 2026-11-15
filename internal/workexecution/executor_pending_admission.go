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
	admission, err := e.store.NewWorkDispatch(producer, e.endpoint, command)
	if err != nil {
		return false, at("build_pending_work_dispatch", err)
	}
	result, err := e.messages.SendWork(ctx, admission, discardSink{})
	if err != nil {
		return false, at("reconcile_pending_work_dispatch", err)
	}
	e.log.Info("pending work admission reconciled", "receipt", true, "work_origin_id", safeID(origin),
		"command_id", safeID(command.CommandID), "operation_id", safeID(result.Accepted.OperationID), "accepted_state", result.Accepted.State)
	return true, nil
}
