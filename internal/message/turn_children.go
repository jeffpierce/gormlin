package message

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const childStopTimeout = 3 * time.Second

// CancellationCause is a closed, body-safe reason carried into a dispatch
// context. It is used in durable cancellation receipts, never populated from
// tool arguments or provider text.
type CancellationCause string

const (
	CancellationCauseOperatorStop   CancellationCause = "operator stopped the turn"
	CancellationCauseParentTurnStop CancellationCause = "the turn that dispatched it was stopped by the operator"
)

func (c CancellationCause) Error() string { return string(c) }

// ChildStopDisposition distinguishes a confirmed pre-start stop from a
// request whose in-flight effect may still be settling.
type ChildStopDisposition string

const (
	ChildStopStopped         ChildStopDisposition = "stopped"
	ChildStopCancelRequested ChildStopDisposition = "cancel_requested"
	ChildStopAlreadyTerminal ChildStopDisposition = "already_terminal"
)

// ChildStopSummary is the parent turn's bounded operator-facing stop receipt.
type ChildStopSummary struct {
	Owned           int
	Stopped         int
	CancelRequested int
	AlreadyTerminal int
	Unconfirmed     int
}

// OwnedChildStopper controls one exact child admitted by one exact parent
// turn. Implementations must use the captured work origin and report only
// observed stop state.
type OwnedChildStopper func(context.Context, CancellationCause) (ChildStopDisposition, error)

type ownedTurnChild struct {
	stopper   OwnedChildStopper
	stopping  bool
	completed bool
}

// RegisterTurnChildStopper binds a child origin to the exact accepted parent
// operation that admitted it. A child admitted after Stop began is stopped
// immediately, closing the admission-versus-cancellation race.
func (a *Authority) RegisterTurnChildStopper(parentOperationID, childOriginID seam.OpaqueID, stop OwnedChildStopper) error {
	if a == nil || parentOperationID == "" || childOriginID == "" || stop == nil {
		return errors.New("turn child ownership is incomplete")
	}
	a.mu.Lock()
	op := a.inFlight[parentOperationID]
	if op == nil || op.terminal {
		a.mu.Unlock()
		a.logWith(parentOperationID, seam.NewOpaqueID()).Info("message: child ownership registration missed",
			"decision_point", "child_ownership", "decision", "parent_operation_not_active",
			"cause", "parent operation already terminal", "child_work_origin_id", childOriginID)
		return nil
	}
	if op.ownedChildren == nil {
		op.ownedChildren = make(map[seam.OpaqueID]*ownedTurnChild)
	}
	if _, exists := op.ownedChildren[childOriginID]; exists {
		a.mu.Unlock()
		return nil
	}
	child := &ownedTurnChild{stopper: stop}
	op.ownedChildren[childOriginID] = child
	op.childStopSummary.Owned++
	stopNow, cause := op.cancelRequested, op.childStopCause
	if stopNow {
		child.stopping = true
		if cause == "" {
			cause = CancellationCauseParentTurnStop
		}
	}
	a.mu.Unlock()

	a.logWith(parentOperationID, op.traceID).Info("message: child ownership linked",
		"decision_point", "child_ownership", "decision", "owned_by_parent_turn",
		"cause", "child admitted by this parent operation", "child_work_origin_id", childOriginID)
	if stopNow {
		ctx, cancel := childStopContext(context.Background())
		defer cancel()
		a.runOwnedChildStop(ctx, childOriginID, op, child, cause)
	}
	return nil
}

// stopOwnedTurnChildren requests cancellation for only the origins registered
// by this operation. The bounded fan-out keeps the Stop path responsive.
func (a *Authority) stopOwnedTurnChildren(ctx context.Context, op *opState) {
	if a == nil || op == nil {
		return
	}
	a.mu.Lock()
	if op.childStopStarted {
		done := op.childStopDone
		a.mu.Unlock()
		waitChildStops(done)
		return
	}
	op.childStopStarted = true
	op.childStopCause = CancellationCauseParentTurnStop
	op.childStopDone = make(chan struct{})
	children := make(map[seam.OpaqueID]*ownedTurnChild, len(op.ownedChildren))
	for origin, child := range op.ownedChildren {
		if child == nil || child.stopping || child.completed {
			continue
		}
		child.stopping = true
		children[origin] = child
	}
	done := op.childStopDone
	if len(children) == 0 {
		close(done)
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()

	stopCtx, cancel := childStopContext(ctx)
	defer cancel()
	results := make(chan childStopResult, len(children))
	for origin, child := range children {
		go func(origin seam.OpaqueID, child *ownedTurnChild) {
			disposition, err := child.stopper(stopCtx, CancellationCauseParentTurnStop)
			results <- childStopResult{origin: origin, disposition: disposition, err: err}
		}(origin, child)
	}

	remaining := len(children)
	timer := time.NewTimer(childStopTimeout)
	defer timer.Stop()
	for remaining > 0 {
		select {
		case result := <-results:
			a.completeOwnedChildStop(op, result)
			remaining--
		case <-timer.C:
			for origin, child := range children {
				a.mu.Lock()
				completed := child.completed
				a.mu.Unlock()
				if !completed {
					a.completeOwnedChildStop(op, childStopResult{origin: origin, err: context.DeadlineExceeded})
					remaining--
				}
			}
			remaining = 0
		}
	}
	close(done)
}

type childStopResult struct {
	origin      seam.OpaqueID
	disposition ChildStopDisposition
	err         error
}

func (a *Authority) runOwnedChildStop(ctx context.Context, origin seam.OpaqueID, op *opState, child *ownedTurnChild, cause CancellationCause) {
	disposition, err := child.stopper(ctx, cause)
	a.completeOwnedChildStop(op, childStopResult{origin: origin, disposition: disposition, err: err})
}

func (a *Authority) completeOwnedChildStop(op *opState, result childStopResult) {
	a.mu.Lock()
	child := op.ownedChildren[result.origin]
	if child == nil || child.completed {
		a.mu.Unlock()
		return
	}
	child.completed = true
	cause := op.childStopCause
	switch {
	case result.err != nil:
		op.childStopSummary.Unconfirmed++
	case result.disposition == ChildStopStopped:
		op.childStopSummary.Stopped++
	case result.disposition == ChildStopCancelRequested:
		op.childStopSummary.CancelRequested++
	case result.disposition == ChildStopAlreadyTerminal:
		op.childStopSummary.AlreadyTerminal++
	default:
		op.childStopSummary.Unconfirmed++
	}
	a.mu.Unlock()
	if cause == "" {
		cause = CancellationCauseParentTurnStop
	}
	a.logWith(op.operationID, op.traceID).Info("message: child cancellation completed",
		"decision_point", "child_cancellation", "decision", childStopDecision(result.disposition, result.err),
		"cause", cause, "child_work_origin_id", result.origin)
}

func childStopDecision(disposition ChildStopDisposition, err error) string {
	if err != nil {
		return "stop_unconfirmed"
	}
	if disposition == "" {
		return "stop_unconfirmed"
	}
	return string(disposition)
}

func childStopContext(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(parent), childStopTimeout)
}

func waitChildStops(done <-chan struct{}) {
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(childStopTimeout):
	}
}

func (a *Authority) childStopNotice(op *opState) string {
	if a == nil || op == nil {
		return ""
	}
	a.mu.Lock()
	if !op.cancelRequested || op.childStopSummary.Owned == 0 {
		a.mu.Unlock()
		return ""
	}
	done := op.childStopDone
	a.mu.Unlock()
	waitChildStops(done)

	a.mu.Lock()
	s := op.childStopSummary
	a.mu.Unlock()
	// User-facing vocabulary is "subagent" (Jeff, 2026-10-21, gormlin:799).
	message := "Turn stopped by the operator. Stopped " + pluralCount(s.Stopped, "subagent") + " it dispatched."
	if s.CancelRequested > 0 {
		message += " Cancellation requested for " + pluralCount(s.CancelRequested, "already running subagent") + "."
	}
	if s.Unconfirmed > 0 {
		message += " The stop could not be confirmed for " + pluralCount(s.Unconfirmed, "subagent") + "; check the Subagents list."
	}
	if s.AlreadyTerminal > 0 {
		message += " " + pluralCount(s.AlreadyTerminal, "subagent") + " had already finished."
	}
	return message
}

func pluralCount(count int, singular string) string {
	if count == 1 {
		return "1 " + singular
	}
	return fmtInt(count) + " " + singular + "s"
}

func fmtInt(value int) string {
	if value < 0 {
		value = 0
	}
	return strconv.Itoa(value)
}
