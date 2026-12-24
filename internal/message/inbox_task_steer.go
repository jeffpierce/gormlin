package message

import (
	"context"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// cancellationCauseSteer ends a turn, not the work: the text of
// the steer is the next turn's input. Any later stop takes its place.
const cancellationCauseSteer CancellationCause = "cut by a steer; the next turn carries its text"

// cutBySteer reports that a steer is ending this turn; how it ended is known
// only once it is recorded.
func (a *Authority) cutBySteer(op *opState) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return op.cancelRequested && op.cancellationCause == cancellationCauseSteer
}

// returnCutTurnInput settles the queued input of a turn a steer cut off, once
// it is known whether the history has the turn: if it does, the worker reads
// the input there and it is delivered. If not, no model saw it, and it goes
// back to the queue for the task's next turn.
func (a *Authority) returnCutTurnInput(job *dispatchJob, outcome seam.Outcome, failure *seam.TypedError) {
	store, ok := a.store.(seam.InboxStore)
	ids := append(append([]seam.OpaqueID(nil), job.op.inboxStartItems...), job.inboxBoundaryItems...)
	if !ok || len(ids) == 0 || !seam.CutBySteer(outcome, failure) {
		return
	}
	state, cause := seam.InboxStatePending, seam.CauseInterruptedBySteer
	if seam.KeptInHistory(outcome, job.partialCommitted) {
		state, cause = seam.InboxStateDelivered, "kept_in_history"
	}
	job.op.inboxStartItems, job.inboxBoundaryItems, job.inboxBoundaryBatch = nil, nil, nil
	ctx := seam.WithInboxDeliveryDiagnosticOwner(context.Background())
	err := store.FinishInbox(ctx, ids, job.op.operationID, state, cause)
	a.logWith(job.op.operationID, job.op.traceID).Info("steer: the cut turn's queued input is settled", "receipt", true,
		"item_ids", ids, "state", state, "cause", cause, "saved", err == nil)
	a.reportInboxWrite(ctx, job, "settle", err)
}

// noteCutTurnInputKept marks the text a cut turn took at a tool round as
// delivered on the turn that is about to be saved to the history: later turns
// read it there, and a summary of the history stops at input that is not.
func (a *Authority) noteCutTurnInputKept(job *dispatchJob, outcome seam.Outcome, failure *seam.TypedError) {
	if job.working == nil || !seam.CutBySteer(outcome, failure) {
		return
	}
	for i := range job.working.Turns {
		for j := range job.working.Turns[i].ControlLinks {
			if link := &job.working.Turns[i].ControlLinks[j]; slices.Contains(job.inboxBoundaryItems, link.InboxItemID) {
				link.InboxDeliveryState = seam.InboxStateDelivered
			}
		}
	}
}

// noteCancellationCause keeps the first cause of a cancel, except that a stop
// replaces a steer's interrupt: the steer only ended the turn, the stop ends
// the work. The caller holds Authority.mu.
func (op *opState) noteCancellationCause(cause CancellationCause) {
	if op.cancellationCause == "" || op.cancellationCause == cancellationCauseSteer {
		op.cancellationCause = cause
	}
}

// stopAfterSteer names the stop when one came after a steer had already
// cancelled the turn's context, which keeps only the first cause.
func (a *Authority) stopAfterSteer(op *opState, cause *seam.UnderlyingCause) *seam.UnderlyingCause {
	if cause == nil || cause.Type != seam.CauseInterruptedBySteer {
		return cause
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	recorded := op.cancellationCause.underlying()
	return &recorded
}
