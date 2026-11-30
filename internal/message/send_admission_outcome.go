package message

import (
	"context"
	"errors"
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
			// Not a failure: the work is sent again once the earlier admission
			// for the same origin finishes.
			op.turn.Set("decision", "deferred")
			op.turn.SetOutcome(seam.UnitOutcomeHeld)
			setTurnCauseValue(op.turn, unsettledCause(unsettled))
			return seam.Accepted{}, admissionErr
		}
		// A deliberate refusal is recorded as the work's decision. An ordinary
		// failure (a write error, a cancelled request) is not a decision: it goes
		// back to the caller as it is, and the same command is sent fresh next time.
		var typedValue seam.TypedError
		var typedPointer *seam.TypedError
		if decide != nil && !errors.As(admissionErr, &typedValue) && !errors.As(admissionErr, &typedPointer) {
			// An ordinary failure: the turn ends with the error as its cause.
			op.turn.Set("refusal_stage", "durable_admission")
			return seam.Accepted{}, admissionErr
		}
		typed := typedErrorFromJournal(admissionErr)
		return a.emitRejection(ctx, cmd, accepted.Envelope, typed, job.sink, decide, log, "journal")
	}
	if existing != nil {
		a.releaseUndispatched(op)
		noteSendDecision(op.turn, *existing, "same_command_replay")
		noteSavedPendingDecision(ctx, op.turn, *existing)
		return *existing, nil
	}
	if call, _ := ctx.Value(retainedWorkCallKey{}).(*retainedWorkCall); call != nil && call.owner != nil {
		pending := &pendingWorkAttempt{job: job, accepted: accepted, pooled: pooled, owner: call.owner, retrying: true}
		a.mu.Lock()
		op.pendingWork = pending
		a.mu.Unlock()
		*providerTransferred = true
		defer func() { a.mu.Lock(); pending.retrying = false; a.mu.Unlock() }()
		result, _, err := a.finishRetainedWork(ctx, pending) // the turn is this send's, held until handoff or release
		return result.Accepted, err
	}
	*providerTransferred = true
	return a.finishAcceptedSend(ctx, job, accepted, pooled, log, nil)
}
