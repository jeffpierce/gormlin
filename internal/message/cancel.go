package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Cancel is a child operation whose causal parent is targetOperationID
// (operation-envelope.v1.md's causal-relationships section, rule C3). It
// never invents a successful result and never claims synchronous
// confirmation (rule C5): the three outcomes below are exactly the ones
// admission-contract section 4 permits, and this method returns the honest
// one instead of guessing between them.
//
// Cancel does not itself emit the target's terminal event. For a queued
// operation it flags cancellation and the dispatch worker's normal step 7
// produces the terminal record through the classifier when it next runs
// that job (see dispatch.go's cancel-before-start branch). For an in-flight
// operation it cancels the dispatch context and the worker's existing
// post-Dispatch path produces the terminal record once the adapter returns —
// Cancel cannot know which happens first, which is exactly why its own
// return value is effect_unobserved in that case. Stop only targets an active
// operation; completed or evicted IDs return not_found.
func (a *Authority) Cancel(ctx context.Context, targetOperationID seam.OpaqueID) (seam.CancelOutcome, error) {
	return a.CancelWithCause(ctx, targetOperationID, CancellationCauseOperatorStop)
}

// CancelWithCause preserves an attributable, fixed-schema cause in the target
// operation context. It is used when a parent Stop cascades to an exact child.
func (a *Authority) CancelWithCause(ctx context.Context, targetOperationID seam.OpaqueID, cause CancellationCause) (seam.CancelOutcome, error) {
	if cause == "" {
		cause = CancellationCauseOperatorStop
	}
	cancelOpID := seam.NewOpaqueID()
	cancelTraceID := seam.NewOpaqueID()
	log := a.logWith(targetOperationID, cancelTraceID).With("cancel_operation_id", string(cancelOpID))

	a.mu.Lock()
	target, inFlight := a.inFlight[targetOperationID]
	var cancelFunc context.CancelFunc
	var cancelCauseFunc context.CancelCauseFunc
	dispatchStarted := false
	var outcome seam.CancelOutcome
	switch {
	case inFlight && !target.dispatchStarted:
		target.cancelRequested = true
		target.shutdownCancellation = false
		if target.cancellationCause == "" {
			target.cancellationCause = cause
		}
		outcome = seam.CancelledBeforeStart
	case inFlight && target.dispatchStarted:
		target.cancelRequested = true
		target.shutdownCancellation = false
		dispatchStarted = true
		cancelCauseFunc = target.cancelCauseFunc
		if target.cancellationCause == "" {
			target.cancellationCause = cause
		}
		cancelFunc = target.cancelFunc
		outcome = seam.CancelEffectUnobserved
	default:
		// Unknown or already evicted from the host's current operation
		// registry. Never claim a Stop was sent or completed.
		outcome = seam.CancelNotFound
	}
	a.mu.Unlock()

	// context.CancelFunc is documented safe to call from any goroutine any
	// number of times, which is what makes calling it after releasing mu
	// safe without a second lock on opState.
	if dispatchStarted && cancelCauseFunc != nil {
		cancelCauseFunc(cause)
	} else if cancelFunc != nil {
		cancelFunc()
	}
	if dispatchStarted {
		a.stopOwnedTurnChildren(ctx, target)
	}

	var children ChildStopSummary
	if inFlight {
		a.mu.Lock()
		children = target.childStopSummary
		a.mu.Unlock()
	}
	log.Info("message: cancel", "receipt", true, "decision_point", "cancellation", "decision", "cancel_requested",
		"target_operation_id", targetOperationID, "outcome", outcome, "cause", cause,
		"children_owned", children.Owned, "children_stopped", children.Stopped,
		"children_cancel_requested", children.CancelRequested,
		"children_already_terminal", children.AlreadyTerminal,
		"children_stop_unconfirmed", children.Unconfirmed)
	return outcome, nil
}
