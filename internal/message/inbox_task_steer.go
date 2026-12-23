package message

import (
	"context"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// cancellationCauseSteer ends a Jobs worker's turn, not its task: the text of
// the steer is the next turn's input. Any later stop takes its place.
const cancellationCauseSteer CancellationCause = "interrupted by a forceful steer; the next turn carries its text"

// taskSteerStore is the conversation store's side of steering a Jobs worker.
type taskSteerStore interface {
	// TaskSteerTarget resolves a steer addressed to any turn of a Jobs attempt
	// to the attempt's newest operation. isTask is false for every other
	// operation; an attempt that is over is refused.
	TaskSteerTarget(ctx context.Context, req seam.LiveControlBegin) (operation seam.OpaqueID, isTask bool, err error)
	// WithdrawTaskHold closes the attempt's open task_hold for a queued steer.
	// It refuses, and takes the steer back out of the queue, when the attempt
	// ended meanwhile.
	WithdrawTaskHold(ctx context.Context, command seam.LiveControlCommand) (*seam.WithdrawnHold, error)
	// NoteSteerInterrupt records on the steer's receipt what it did.
	NoteSteerInterrupt(ctx context.Context, command seam.OpaqueID, disposition string, hold *seam.WithdrawnHold) (seam.LiveControlCommand, error)
}

// interruptTaskTurn is a forceful steer of a Jobs worker. The text is queued
// first, one append to the inbox queue log: a text that cannot be queued
// interrupts nothing, and the next turn, which starts as soon as this one
// ends, always finds it. Then the running turn is cancelled; the Jobs owner
// judges it as interrupted and the attempt goes on.
func (a *Authority) interruptTaskTurn(ctx context.Context, store seam.InboxControlStore, tasks taskSteerStore, req seam.LiveControlBegin, arrived time.Time) (seam.LiveControlCommand, error) {
	operation, by := req.Target.OperationID, liveControlActor(req.Actor)
	log := a.logWith(operation, "")
	a.mu.Lock()
	op := a.inFlight[operation]
	stopping := op != nil && op.cancelRequested && op.cancellationCause != cancellationCauseSteer
	a.mu.Unlock()
	if stopping {
		log.Info("forceful steer refused", "receipt", true, "control_command_id", req.CommandID, "steered_by", by, "cause", "operation_already_stopping")
		return seam.LiveControlCommand{}, seam.TypedError{Code: seam.CodeCancelled, Phase: seam.PhaseCancellation, Retryability: seam.RetryNever,
			Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
			Message:         "The steer was not sent: someone already stopped this worker, and the stop ends its task.",
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: seam.CauseTaskOver}}
	}
	submitted, err := store.SubmitInboxControl(ctx, req)
	if err != nil {
		log.Warn("forceful steer refused: its text could not be queued", "receipt", true, "control_command_id", req.CommandID, "steered_by", by,
			"cause", err.Error(), "effect", "the worker's turn was not interrupted")
		return submitted.Command, err
	}
	queued := time.Since(arrived)
	a.rememberInboxOwner(submitted.Owner)
	hold, err := tasks.WithdrawTaskHold(ctx, submitted.Command)
	if err != nil {
		log.Info("forceful steer refused", "receipt", true, "control_command_id", req.CommandID, "steered_by", by,
			"cause", err.Error(), "effect", "the worker's turn was not interrupted")
		return submitted.Command, err
	}
	outcome, err := a.CancelWithCause(seam.WithCancelActor(context.WithoutCancel(ctx), by, "inbox.forceful_steer"), operation, cancellationCauseSteer)
	if err != nil {
		return submitted.Command, err
	}
	disposition, question := seam.LiveDispositionInterrupted, seam.OpaqueID("")
	if outcome == seam.CancelNotFound {
		disposition = seam.LiveDispositionBetweenTurns
	}
	if hold != nil {
		question = hold.HoldID
	}
	log.Info("forceful steer: the next turn of the task carries its text", "receipt", true, "control_command_id", req.CommandID, "steered_by", by,
		"disposition", disposition, "outcome", outcome, "withdrawn_hold_id", question,
		"arrived_to_queued_ms", queued.Milliseconds(), "arrived_to_cancel_ms", time.Since(arrived).Milliseconds())
	command, err := tasks.NoteSteerInterrupt(ctx, submitted.Command.CommandID, disposition, hold)
	a.scheduleInbox(submitted.Item.ConversationID)
	return command, err
}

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
	a.logWith(job.op.operationID, job.op.traceID).Info("forceful steer: the interrupted turn's queued input is settled", "receipt", true,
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
