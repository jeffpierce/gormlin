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
	CancellationCauseOperatorStop CancellationCause = "operator stopped the turn"
	// CancellationCauseParentTurnStop stops a subagent admitted after the turn
	// that dispatched it was stopped. A subagent admitted before the stop never
	// receives it: a turn's stop ends only that turn.
	CancellationCauseParentTurnStop CancellationCause = "the turn that dispatched it was stopped by the operator"
)

func (c CancellationCause) Error() string { return string(c) }

// underlying is the cause a cancelled operation is recorded with.
func (c CancellationCause) underlying() seam.UnderlyingCause {
	kind := "operation_cancelled"
	if c == cancellationCauseSteer {
		kind = seam.CauseInterruptedBySteer
	}
	return seam.UnderlyingCause{Source: "internal/message", Type: kind, Message: string(c)}
}

// Is makes a cause read as context.Canceled where a caller returns
// context.Cause(ctx) itself (net/http does): a stop is a cancellation, never
// classified as a failure.
func (c CancellationCause) Is(target error) bool { return target == context.Canceled }

// ChildStopDisposition distinguishes a confirmed pre-start stop from a
// request whose in-flight effect may still be settling.
type ChildStopDisposition string

const (
	ChildStopStopped         ChildStopDisposition = "stopped"
	ChildStopCancelRequested ChildStopDisposition = "cancel_requested"
	ChildStopAlreadyTerminal ChildStopDisposition = "already_terminal"
)

// ChildStopSummary counts the subagents a turn started, for its stop receipt.
// LeftRunning is how many the turn's stop left running. Stopped,
// CancelRequested, AlreadyTerminal and Unconfirmed count only subagents
// admitted after the stop began, the one case in which a turn's stop reaches
// a subagent.
type ChildStopSummary struct {
	Owned           int
	LeftRunning     int
	Stopped         int
	CancelRequested int
	AlreadyTerminal int
	Unconfirmed     int
}

// OwnedChildStopper stops one exact subagent admitted by one exact parent
// turn. It runs only for a subagent admitted after that turn's stop began and
// must report only observed stop state.
type OwnedChildStopper func(context.Context, CancellationCause) (ChildStopDisposition, error)

// OwnedChildObserver reads, without changing anything, whether one exact
// subagent has finished. A stopped turn's closing line is built from it.
type OwnedChildObserver func(context.Context) (finished bool, err error)

type ownedTurnChild struct {
	stopper  OwnedChildStopper
	observer OwnedChildObserver
	// stopping marks a subagent admitted after the turn's stop began.
	stopping  bool
	completed bool
	// disposition is the observed result of that stop; empty when unconfirmed.
	disposition ChildStopDisposition
}

// RegisterTurnChildStopper binds a subagent's origin to the exact accepted
// turn that admitted it. A turn's stop ends only that turn, so a subagent it
// started keeps running after the stop. The one exception is a subagent
// admitted after the stop began, because its spawn call was still admitting
// when Stop landed: it is stopped here at once, so no new work starts after
// Stop and the model never learns of a subagent whose spawn result was
// discarded. This is the only case in which a turn's stop reaches a subagent.
func (a *Authority) RegisterTurnChildStopper(parentOperationID, childOriginID seam.OpaqueID, stop OwnedChildStopper, observe OwnedChildObserver) error {
	if a == nil || parentOperationID == "" || childOriginID == "" || stop == nil || observe == nil {
		return errors.New("turn child ownership is incomplete")
	}
	a.mu.Lock()
	op := a.inFlight[parentOperationID]
	if op == nil {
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
	stopNow := op.cancelRequested
	op.ownedChildren[childOriginID] = &ownedTurnChild{stopper: stop, observer: observe, stopping: stopNow}
	op.childStopSummary.Owned++
	a.mu.Unlock()

	log := a.logWith(parentOperationID, op.traceID)
	if !stopNow {
		log.Info("message: child ownership linked",
			"decision_point", "child_ownership", "decision", "owned_by_parent_turn",
			"cause", "child admitted by this parent operation", "child_work_origin_id", childOriginID)
		return nil
	}
	log.Info("message: child ownership linked",
		"decision_point", "child_ownership", "decision", "stop_admitted_after_stop",
		"cause", "admitted after the turn that dispatched it was stopped; no new work starts after Stop",
		"child_work_origin_id", childOriginID)
	ctx, cancel := childStopContext(context.Background())
	defer cancel()
	disposition, err := stop(ctx, CancellationCauseParentTurnStop)
	a.completeOwnedChildStop(op, childOriginID, disposition, err)
	return nil
}

func (a *Authority) completeOwnedChildStop(op *opState, origin seam.OpaqueID, disposition ChildStopDisposition, err error) {
	a.mu.Lock()
	child := op.ownedChildren[origin]
	if child == nil || child.completed {
		a.mu.Unlock()
		return
	}
	child.completed = true
	decision := childStopDecision(disposition, err)
	switch decision {
	case string(ChildStopStopped):
		op.childStopSummary.Stopped++
	case string(ChildStopCancelRequested):
		op.childStopSummary.CancelRequested++
	case string(ChildStopAlreadyTerminal):
		op.childStopSummary.AlreadyTerminal++
	default:
		op.childStopSummary.Unconfirmed++
	}
	if decision != "stop_unconfirmed" {
		child.disposition = disposition
	}
	a.mu.Unlock()
	attrs := []any{"decision_point", "child_cancellation", "decision", decision,
		"cause", CancellationCauseParentTurnStop, "child_work_origin_id", origin}
	if err != nil {
		attrs = append(attrs, "stop_error_type", typedCauseType(err))
	}
	a.logWith(op.operationID, op.traceID).Info("message: child cancellation completed", attrs...)
}

func childStopDecision(disposition ChildStopDisposition, err error) string {
	if err != nil {
		return "stop_unconfirmed"
	}
	switch disposition {
	case ChildStopStopped, ChildStopCancelRequested, ChildStopAlreadyTerminal:
		return string(disposition)
	default:
		return "stop_unconfirmed"
	}
}

func childStopContext(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(parent), childStopTimeout)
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
