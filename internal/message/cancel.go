package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Cancel is a child operation whose causal parent is targetOperationID
// (a causal relationship). It
// never invents a successful result and never claims synchronous
// confirmation: the three outcomes below are exactly the ones
// admission permits, and this method returns the honest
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
	return a.cancelWithGuard(ctx, targetOperationID, cause, nil)
}

// CancelGuard acquires the caller's short-lived authority for this exact
// target. The guard must clean up any partial acquisition if it panics; its
// release must not invoke callbacks or panic. A guard returning an error may
// also return a release to dispose of partially acquired scope.
type CancelGuard func(context.Context, seam.OpaqueID) (release func(), err error)

// CancelWithGuard commits the exact in-flight cancellation while the guard
// is held. Scope and message locks are released before any cancellation or
// child-stop callback. A refused guard leaves the target unchanged.
func (a *Authority) CancelWithGuard(ctx context.Context, targetOperationID seam.OpaqueID, cause CancellationCause, guard CancelGuard) (seam.CancelOutcome, error) {
	if guard == nil {
		return "", errors.New("message: cancellation guard is required")
	}
	return a.cancelWithGuard(ctx, targetOperationID, cause, guard)
}

func (a *Authority) cancelWithGuard(ctx context.Context, targetOperationID seam.OpaqueID, cause CancellationCause, guard CancelGuard) (seam.CancelOutcome, error) {
	if cause == "" {
		cause = CancellationCauseOperatorStop
	}
	cancelOpID := seam.NewOpaqueID()
	cancelTraceID := seam.NewOpaqueID()
	log := a.logWith(targetOperationID, cancelTraceID).With("cancel_operation_id", string(cancelOpID))
	var release func()
	if guard != nil {
		var err error
		release, err = guard(ctx, targetOperationID)
		if err != nil {
			if release != nil {
				release()
			}
			return "", err
		}
		if release == nil {
			return "", errors.New("message: cancellation guard returned no release")
		}
		defer func() {
			if release != nil {
				release()
			}
		}()
	}
	var target *opState
	var inFlight bool
	var targetMismatch bool
	var cancelFunc context.CancelFunc
	var cancelCauseFunc context.CancelCauseFunc
	dispatchStarted := false
	var outcome seam.CancelOutcome
	func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		target, inFlight = a.inFlight[targetOperationID]
		if guard != nil && inFlight && (target == nil || target.operationID != targetOperationID) {
			targetMismatch = true
			return
		}
		switch {
		case inFlight && !target.dispatchStarted:
			target.cancelRequested = true
			cancelFunc, cancelCauseFunc = target.cancelFunc, target.cancelCauseFunc
			target.shutdownCancellation = false
			if target.cancellationCause == "" {
				target.cancellationCause = cause
			}
			outcome = seam.CancelledBeforeStart
		case inFlight && target.dispatchStarted:
			target.cancelRequested = true
			cancelFunc, cancelCauseFunc = target.cancelFunc, target.cancelCauseFunc
			target.shutdownCancellation = false
			dispatchStarted = true
			if target.cancellationCause == "" {
				target.cancellationCause = cause
			}
			outcome = seam.CancelEffectUnobserved
		default:
			// Unknown or already evicted from the host's current operation
			// registry. Never claim a Stop was sent or completed.
			outcome = seam.CancelNotFound
		}
	}()
	if release != nil {
		unlock := release
		release = nil
		unlock()
	}
	if targetMismatch {
		return "", errors.New("message: cancellation target identity is inconsistent")
	}

	// context.CancelFunc is documented safe to call from any goroutine any
	// number of times, which is what makes calling it after releasing mu
	// safe without a second lock on opState.
	if cancelCauseFunc != nil {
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
