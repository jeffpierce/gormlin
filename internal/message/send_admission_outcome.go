package message

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) finishSendAdmission(ctx context.Context, job *dispatchJob, accepted seam.Accepted, existing *seam.Accepted, admissionErr error, decide workDecisionFunc, pooled *poolPick, log *slog.Logger, providerTransferred, keepWorkSlot *bool) (seam.Accepted, error) {
	op, cmd := job.op, job.cmd
	if admissionErr != nil {
		var inboxUnsettled *seam.InboxStartAdmissionUnsettledError
		hold, _ := ctx.Value(inboxStartReservationKey{}).(seam.InboxStartHold)
		if a.inboxStartRefusedBeforeAdmission(ctx, hold, op.operationID, admissionErr) {
			hold = nil
		}
		if hold != nil && (!errors.As(admissionErr, &inboxUnsettled) || inboxUnsettled.OperationID == op.operationID) {
			pending, retainErr := a.retainInboxStart(ctx, job, accepted, pooled)
			if pending != nil {
				*providerTransferred = true
				_ = pending.hold.MarkUncertain(op.operationID)
			}
			return seam.Accepted{}, &seam.InboxStartAdmissionUnsettledError{OperationID: op.operationID, Cause: errors.Join(admissionErr, retainErr)}
		}
		var unsettled *seam.WorkAdmissionUnsettledError
		var retained *retainedWorkError
		if errors.As(admissionErr, &unsettled) && errors.As(admissionErr, &retained) && unsettled.OperationID == op.operationID {
			a.mu.Lock()
			op.pendingWork = &pendingWorkAttempt{job: job, accepted: accepted, pooled: pooled, owner: retained.owner}
			a.mu.Unlock()
			*providerTransferred, *keepWorkSlot = true, true
			log.Error("message: work admission retained for reconciliation", "module", "message", "operation_id", op.operationID, "command_id", cmd.CommandID,
				"effect", "the original operation remains cancellable; provider dispatch has not started", "cause_type", fmt.Sprintf("%T", unsettled.Cause))
			return seam.Accepted{}, admissionErr
		}
		a.releaseUndispatched(op)
		if errors.As(admissionErr, &unsettled) {
			log.Error("message: work admission unsettled", "module", "message", "operation_id", op.operationID, "command_id", cmd.CommandID,
				"effect", "the exact admission remains unresolved; no refusal or provider dispatch was recorded", "cause_type", fmt.Sprintf("%T", unsettled.Cause))
			return seam.Accepted{}, admissionErr
		}
		typed := typedErrorFromJournal(admissionErr)
		return a.emitRejection(ctx, cmd, accepted.Envelope, typed, job.sink, decide, log, "journal")
	}
	if existing != nil {
		a.releaseUndispatched(op)
		logSendAcceptance(log, cmd, *existing, "same_command_replay")
		return *existing, nil
	}
	if hold, _ := ctx.Value(inboxStartReservationKey{}).(seam.InboxStartHold); hold != nil {
		pending, retainErr := a.retainInboxStart(ctx, job, accepted, pooled)
		if pending != nil {
			*providerTransferred = true
		}
		if retainErr == nil {
			retainErr = hold.TransferAccepted(op.operationID)
		}
		if retainErr != nil {
			_ = hold.MarkUncertain(op.operationID)
			return seam.Accepted{}, &seam.InboxStartAdmissionUnsettledError{OperationID: op.operationID, Cause: retainErr}
		}
		a.mu.Lock()
		pending.transferred = true
		a.mu.Unlock()
		return a.finishAcceptedSend(ctx, job, accepted, pooled, log, nil, pending)
	}
	if call, _ := ctx.Value(retainedWorkCallKey{}).(*retainedWorkCall); call != nil && call.owner != nil {
		pending := &pendingWorkAttempt{job: job, accepted: accepted, pooled: pooled, owner: call.owner, retrying: true, reconciled: true}
		a.mu.Lock()
		op.pendingWork = pending
		a.mu.Unlock()
		*providerTransferred, *keepWorkSlot = true, true
		defer func() { a.mu.Lock(); pending.retrying = false; a.mu.Unlock() }()
		result, err := a.finishRetainedWork(ctx, pending, nil)
		return result.Accepted, err
	}
	*providerTransferred = true
	return a.finishAcceptedSend(ctx, job, accepted, pooled, log, nil, nil)
}
