package message

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) finishSendAdmission(ctx context.Context, job *dispatchJob, accepted seam.Accepted, existing *seam.Accepted, admissionErr error, decide workDecisionFunc, pooled *poolPick, log *slog.Logger, providerTransferred *bool) (seam.Accepted, error) {
	op, cmd := job.op, job.cmd
	if admissionErr != nil {
		// A failed admission is over here: the conversation owner settled its own
		// side at the failure, so nothing is retained for a later reconcile.
		var unsettled *seam.WorkAdmissionUnsettledError
		a.releaseUndispatched(op)
		if errors.As(admissionErr, &unsettled) {
			log.Warn("message: work admission refused while an earlier one for the same origin is handed off", "module", "message", "operation_id", op.operationID, "command_id", cmd.CommandID,
				"effect", "this work was not admitted and no provider dispatch started; it is sent again once the earlier admission finishes", "cause_type", fmt.Sprintf("%T", unsettled.Cause))
			return seam.Accepted{}, admissionErr
		}
		// A deliberate refusal is recorded as the work's decision. An ordinary
		// failure (a write error, a cancelled request) is not a decision: it goes
		// back to the caller as it is, and the same command is sent fresh next time.
		var typedValue seam.TypedError
		var typedPointer *seam.TypedError
		if decide != nil && !errors.As(admissionErr, &typedValue) && !errors.As(admissionErr, &typedPointer) {
			log.Warn("message: work admission failed; not recorded as a refusal", "module", "message", "decision_point", "durable_admission",
				"operation_id", op.operationID, "command_id", cmd.CommandID, "cause", admissionErr.Error(),
				"effect", "nothing was queued or sent; the same command is admitted afresh when it is sent again")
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
	if call, _ := ctx.Value(retainedWorkCallKey{}).(*retainedWorkCall); call != nil && call.owner != nil {
		pending := &pendingWorkAttempt{job: job, accepted: accepted, pooled: pooled, owner: call.owner, retrying: true}
		a.mu.Lock()
		op.pendingWork = pending
		a.mu.Unlock()
		*providerTransferred = true
		defer func() { a.mu.Lock(); pending.retrying = false; a.mu.Unlock() }()
		result, err := a.finishRetainedWork(ctx, pending)
		return result.Accepted, err
	}
	*providerTransferred = true
	return a.finishAcceptedSend(ctx, job, accepted, pooled, log, nil)
}
