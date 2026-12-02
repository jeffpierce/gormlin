package message

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// notStarted is admission's refusal of a call it stopped before the handler
// ran: typed, so the call's unit event records a cancellation with no effect
// (tools.NotStartedError), and carrying the stop's own cause. An operation
// whose cancel was requested before its context ended carries
// context.Canceled.
//
// The message names what stopped it: subject, then "timed out" for a passed
// deadline or "cancelled" otherwise, then where it was (stage).
func notStarted(ctx context.Context, subject, stage string) error {
	cause := context.Cause(ctx)
	if cause == nil {
		cause = context.Canceled
	}
	verb := "cancelled"
	if errors.Is(cause, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		verb = "timed out"
		if !errors.Is(cause, context.DeadlineExceeded) {
			cause = fmt.Errorf("%w: %w", context.DeadlineExceeded, cause)
		}
	}
	return &tools.NotStartedError{Message: subject + " " + verb + " " + stage, Cause: cause}
}

// hostToolAdmission is the pre-registry native admission fence. The actual
// host-call count is owned by EnterTool, so a wait cannot strand an effect
// between this check and registry execution.
func (a *Authority) hostToolAdmission(op *opState) func(context.Context) bool {
	return func(ctx context.Context) bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return ctx.Err() == nil && !op.cancelRequested
	}
}

func (a *Authority) operatorWaitClass() func(string) bool {
	return func(name string) bool {
		return a.toolRegistry != nil && a.toolRegistry.IsOperatorWait(name)
	}
}

func (a *Authority) enterTool(op *opState) func(context.Context, string, bool) (func(context.Context) error, error) {
	return func(ctx context.Context, callID string, operatorWait bool) (func(context.Context) error, error) {
		if operatorWait {
			return a.enterOperatorWait(ctx, op, callID)
		}
		return a.enterNormalTool(ctx, op, callID)
	}
}

func (a *Authority) enterNormalTool(ctx context.Context, op *opState, callID string) (func(context.Context) error, error) {
	for {
		a.mu.Lock()
		if ctx.Err() != nil || op.cancelRequested {
			a.mu.Unlock()
			return nil, notStarted(ctx, "tool call", "before admission")
		}
		if !op.operatorWaitActive {
			op.hostCalls++
			a.mu.Unlock()
			var once sync.Once
			return func(doneCtx context.Context) error {
				once.Do(func() { a.leaveTool(op) })
				return nil
			}, nil
		}
		wake := op.hostGate
		a.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, notStarted(ctx, "tool call", "while operator wait is active")
		case <-wake:
		}
	}
}

func (a *Authority) enterOperatorWait(ctx context.Context, op *opState, callID string) (func(context.Context) error, error) {
	var queued *operatorWaitRequest
	// changed: this call moved the operation into or out of operator_wait; unlock pushes it once Authority.mu is released.
	changed := false
	unlock := func() {
		a.mu.Unlock()
		if changed {
			changed = false
			a.notifyWork(op.conversationID)
		}
	}
	for {
		a.mu.Lock()
		if ctx.Err() != nil || op.cancelRequested {
			if op.operatorWaitActive && op.operatorWaitCallID == callID {
				changed = a.clearOperatorWaitLocked(op, !op.cancelRequested) || changed
			}
			if queued != nil {
				a.removeOperatorWaitLocked(op, queued)
			}
			unlock()
			return nil, notStarted(ctx, "operator wait", "before admission")
		}
		if op.operatorWaitActive && op.operatorWaitCallID != callID {
			queued = &operatorWaitRequest{callID: callID, ready: make(chan struct{})}
			op.operatorWaitQueue = append(op.operatorWaitQueue, queued)
			queuedBehind := op.operatorWaitCallID
			parked := a.parkedWaits
			a.mu.Unlock()
			a.operatorWaitEvent(op, "operator_wait_queued", callID, queuedBehind, 0, parked)
			select {
			case <-ctx.Done():
				a.mu.Lock()
				if op.operatorWaitActive && op.operatorWaitCallID == callID {
					changed = a.clearOperatorWaitLocked(op, !op.cancelRequested) || changed
				} else {
					a.removeOperatorWaitLocked(op, queued)
				}
				unlock()
				return nil, notStarted(ctx, "operator wait", "while queued")
			case <-queued.ready:
				continue
			}
		}
		if !op.operatorWaitActive {
			op.operatorWaitCallID = callID
			op.operatorWaitActive = true
			op.hostGate = make(chan struct{})
			a.parkedWaits++
			changed = true
		}
		for op.hostCalls > 0 {
			wake := op.hostCallsChanged
			unlock()
			select {
			case <-ctx.Done():
				a.cancelOperatorWait(op)
				return nil, notStarted(ctx, "operator wait", "while draining host calls")
			case <-wake:
			}
			a.mu.Lock()
			if op.hostCalls == 0 {
				break
			}
		}
		if ctx.Err() != nil || op.cancelRequested {
			changed = a.clearOperatorWaitLocked(op, !op.cancelRequested) || changed
			unlock()
			return nil, notStarted(ctx, "operator wait", "before it parked")
		}
		if !op.executionActive {
			changed = a.clearOperatorWaitLocked(op, true) || changed
			unlock()
			return nil, fmt.Errorf("operator wait dispatch execution is not active")
		}
		op.executionActive = false
		op.parked = true
		op.operatorWaitRunning = true
		op.operatorWaitStarted = time.Now()
		changed = true
		unlock()
		a.operatorWaitEvent(op, "operator_wait_parked", callID, "", 0, a.parkedWaitCount(), waitingOn(ctx))
		var once sync.Once
		return func(doneCtx context.Context) error {
			var completionErr error
			once.Do(func() { completionErr = a.completeOperatorWait(doneCtx, op) })
			return completionErr
		}, nil
	}
}

func (a *Authority) completeOperatorWait(ctx context.Context, op *opState) error {
	err := a.resumeDispatchExecution(ctx, op)
	a.mu.Lock()
	callID := op.operatorWaitCallID
	waited := elapsedSince(op.operatorWaitStarted)
	cancelled := err != nil || ctx.Err() != nil || op.cancelRequested
	if cancelled && op.executionActive {
		op.executionActive = false
	}
	a.clearOperatorWaitLocked(op, !op.cancelRequested)
	a.mu.Unlock()
	a.notifyWork(op.conversationID)
	if cancelled {
		a.operatorWaitEvent(op, "operator_wait_cancelled", callID, "", waited, a.parkedWaitCount())
		if err == nil {
			err = context.Canceled
		}
		return err
	}
	a.operatorWaitEvent(op, "operator_wait_resumed", callID, "", waited, a.parkedWaitCount())
	return nil
}

// clearOperatorWaitLocked reports whether it ended a wait (the caller pushes the change after unlocking).
func (a *Authority) clearOperatorWaitLocked(op *opState, promote bool) bool {
	if !op.operatorWaitActive {
		return false
	}
	if a.parkedWaits > 0 {
		a.parkedWaits--
	}
	op.operatorWaitCallID = ""
	op.operatorWaitActive = false
	op.parked = false
	op.operatorWaitRunning = false
	if promote && !op.cancelRequested && len(op.operatorWaitQueue) > 0 {
		next := op.operatorWaitQueue[0]
		copy(op.operatorWaitQueue, op.operatorWaitQueue[1:])
		op.operatorWaitQueue[len(op.operatorWaitQueue)-1] = nil
		op.operatorWaitQueue = op.operatorWaitQueue[:len(op.operatorWaitQueue)-1]
		op.operatorWaitCallID = next.callID
		op.operatorWaitActive = true
		op.operatorWaitStarted = time.Now()
		a.parkedWaits++
		close(next.ready)
		return true
	}
	if op.hostGate != nil {
		close(op.hostGate)
	}
	op.hostGate = make(chan struct{})
	op.operatorWaitStarted = time.Time{}
	return true
}

func (a *Authority) removeOperatorWaitLocked(op *opState, request *operatorWaitRequest) {
	for i, queued := range op.operatorWaitQueue {
		if queued != request {
			continue
		}
		copy(op.operatorWaitQueue[i:], op.operatorWaitQueue[i+1:])
		op.operatorWaitQueue[len(op.operatorWaitQueue)-1] = nil
		op.operatorWaitQueue = op.operatorWaitQueue[:len(op.operatorWaitQueue)-1]
		return
	}
}

func (a *Authority) cancelOperatorWait(op *opState) {
	a.mu.Lock()
	if op.operatorWaitActive {
		callID := op.operatorWaitCallID
		waited := elapsedSince(op.operatorWaitStarted)
		a.clearOperatorWaitLocked(op, !op.cancelRequested)
		a.mu.Unlock()
		a.notifyWork(op.conversationID)
		a.operatorWaitEvent(op, "operator_wait_cancelled", callID, "", waited, a.parkedWaitCount())
		return
	}
	a.mu.Unlock()
}
func (a *Authority) leaveTool(op *opState) {
	a.mu.Lock()
	if op.hostCalls > 0 {
		op.hostCalls--
	}
	close(op.hostCallsChanged)
	op.hostCallsChanged = make(chan struct{})
	a.mu.Unlock()
}

func (a *Authority) resumeDispatchExecution(ctx context.Context, op *opState) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-a.stopCh:
		return fmt.Errorf("operator wait scheduler stopped")
	default:
	}
	a.mu.Lock()
	cancelled := op.cancelRequested || ctx.Err() != nil
	if !cancelled {
		op.executionActive = true
		op.parked = false
	}
	a.mu.Unlock()
	if cancelled {
		return context.Canceled
	}
	// A policy park resumes here: operator_wait -> running.
	a.notifyWork(op.conversationID)
	return nil
}

// IsOperatorWaiting reports the exact live operation/tool owner of a wait.
// It is a capability check for the durable ruling consumer, not a state query.
func (a *Authority) IsOperatorWaiting(operationID seam.OpaqueID, toolCallID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	op := a.inFlight[operationID]
	return op != nil && op.operatorWaitActive && op.parked && !op.executionActive && op.operatorWaitCallID == toolCallID && !op.cancelRequested
}
