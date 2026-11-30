//go:build windows

package singleinstance

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

var errPipeListenerClosing = errors.New("singleinstance: pipe listener is closing")

// responseDrainPhase names the read that watches the peer close its end after
// the response. Its normal end is the peer going away, not an I/O failure.
const responseDrainPhase = "response_drain"

// pipePeerEnded reports the pipe statuses that mean the peer closed its end of
// an established pipe: ERROR_BROKEN_PIPE is "The pipe has been ended.", the
// status an orderly restart leaves behind when the forwarder closes without
// reading (observed 2026-11-29 15:08:36.841 in the same microsecond as
// app.restart.requested). ERROR_NO_DATA is the same end arriving as a write
// status, and ERROR_PIPE_NOT_CONNECTED is the end seen after the peer is gone.
func pipePeerEnded(err error) bool {
	return errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA) ||
		errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED)
}

type pipeIOState struct {
	overlapped windows.Overlapped
	reported   uint32
}

type pipeIOOperation struct {
	state *pipeIOState
	event windows.Handle
	phase string
	start time.Time

	mu              sync.Mutex
	cancelRequested bool
	cancelResult    string
	cancelErr       error
	cancelAt        time.Time
}

type pipeIOObserver struct {
	log     *slog.Logger
	rootKey string
	side    string
}

func newPipeIOOperation(phase string) (*pipeIOOperation, error) {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("singleinstance: create %s completion event: %w", phase, err)
	}
	state := &pipeIOState{}
	state.overlapped.HEvent = event
	return &pipeIOOperation{state: state, event: event, phase: phase, start: time.Now()}, nil
}

func (op *pipeIOOperation) recordCancel(err error) {
	op.mu.Lock()
	defer op.mu.Unlock()
	// A concurrent second CancelIoEx can return ERROR_NOT_FOUND after the first
	// request already canceled this operation. Keep the successful request as
	// the lifecycle fact; the second caller logs its own result separately.
	if op.cancelRequested && op.cancelResult == "requested" && errors.Is(err, windows.ERROR_NOT_FOUND) {
		return
	}
	op.cancelRequested = true
	op.cancelAt = time.Now()
	switch {
	case err == nil:
		op.cancelResult = "requested"
		op.cancelErr = nil
	case errors.Is(err, windows.ERROR_NOT_FOUND):
		op.cancelResult = "operation_not_pending"
	default:
		op.cancelResult = "request_failed"
		op.cancelErr = err
	}
}

func (op *pipeIOOperation) cancelState() (bool, string, error) {
	op.mu.Lock()
	defer op.mu.Unlock()
	return op.cancelRequested, op.cancelResult, op.cancelErr
}

func (op *pipeIOOperation) cancelElapsed() time.Duration {
	op.mu.Lock()
	cancelAt := op.cancelAt
	op.mu.Unlock()
	if cancelAt.IsZero() {
		return 0
	}
	return time.Since(cancelAt)
}

func (l *pipeListener) startOperation(op *pipeIOOperation, issue func() error) (pending bool, registered bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return false, false, errPipeListenerClosing
	}
	l.active = op
	registered = true
	err = issue()
	pending = errors.Is(err, windows.ERROR_IO_PENDING)
	return pending, registered, err
}

func (l *pipeListener) finishOperation(op *pipeIOOperation) {
	l.mu.Lock()
	if l.active == op {
		l.active = nil
	}
	l.mu.Unlock()
}

func (l *pipeListener) cancelOperation(op *pipeIOOperation) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active != op {
		op.recordCancel(windows.ERROR_NOT_FOUND)
		return nil
	}
	err := windows.CancelIoEx(l.handle, &op.state.overlapped)
	op.recordCancel(err)
	if errors.Is(err, windows.ERROR_NOT_FOUND) {
		return nil
	}
	return err
}

func (l *pipeListener) cancelActive() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return nil
	}
	l.closing = true
	if l.active == nil {
		return nil
	}
	err := windows.CancelIoEx(l.handle, &l.active.state.overlapped)
	active := l.active
	active.recordCancel(err)
	attrs := []any{"module", "singleinstance", "root_key", l.holder.names.Key, "side", "server",
		"phase", active.phase, "elapsed_ms", time.Since(active.start).Milliseconds(),
		"cancel_requested", true, "completion_observed", false}
	if errors.Is(err, windows.ERROR_NOT_FOUND) {
		attrs = append(attrs, "cancel_result", "operation_not_pending")
	} else if err != nil {
		attrs = append(attrs, "cancel_result", "request_failed", "cancel_error_type", fmt.Sprintf("%T", err), "cancel_error", err.Error())
	} else {
		attrs = append(attrs, "cancel_result", "requested")
	}
	l.holder.log.Info("single instance pipe cancellation requested", attrs...)
	if err != nil && !errors.Is(err, windows.ERROR_NOT_FOUND) {
		l.holder.log.Warn("single instance pipe cancellation request failed", "module", "singleinstance",
			"root_key", l.holder.names.Key, "side", "server", "phase", active.phase,
			"cancel_result", "request_failed", "error_type", fmt.Sprintf("%T", err), "error", err.Error())
	}
	if errors.Is(err, windows.ERROR_NOT_FOUND) {
		return nil
	}
	return err
}

func pipeWaitMilliseconds(deadline time.Time) (uint32, bool) {
	if deadline.IsZero() {
		return windows.INFINITE, false
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return 0, true
	}
	milliseconds := uint64((remaining + time.Millisecond - 1) / time.Millisecond)
	if milliseconds >= uint64(windows.INFINITE) {
		milliseconds = uint64(windows.INFINITE - 1)
	}
	return uint32(milliseconds), false
}

func runPipeIO(handle windows.Handle, listener *pipeListener, phase string, deadline time.Time, buffer []byte, observer pipeIOObserver, issue func(*windows.Overlapped, *uint32) error) (count uint32, resultErr error) {
	op, err := newPipeIOOperation(phase)
	if err != nil {
		return 0, err
	}

	var pinner runtime.Pinner
	pinner.Pin(op.state)
	if len(buffer) != 0 {
		pinner.Pin(&buffer[0])
	}
	registered := false
	defer func() {
		if registered {
			listener.finishOperation(op)
		}
		runtime.KeepAlive(buffer)
		runtime.KeepAlive(op.state)
		pinner.Unpin()
		if closeErr := windows.CloseHandle(op.event); closeErr != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("singleinstance: close %s completion event: %w", phase, closeErr))
		}
	}()

	if !deadline.IsZero() && !time.Now().Before(deadline) {
		return 0, fmt.Errorf("singleinstance: %s deadline expired before I/O started: %w", phase, context.DeadlineExceeded)
	}

	var pending bool
	var startErr error
	issueCall := func() error { return issue(&op.state.overlapped, &op.state.reported) }
	if listener != nil {
		pending, registered, startErr = listener.startOperation(op, issueCall)
	} else {
		startErr = issueCall()
		pending = errors.Is(startErr, windows.ERROR_IO_PENDING)
	}

	if errors.Is(startErr, windows.ERROR_PIPE_CONNECTED) {
		return 0, startErr
	}
	if errors.Is(startErr, errPipeListenerClosing) {
		return 0, startErr
	}
	switch {
	case pending:
		count, resultErr = waitPipeIO(handle, listener, op, deadline, observer)
	case startErr == nil || errors.Is(startErr, windows.ERROR_MORE_DATA):
		resultErr = windows.GetOverlappedResult(handle, &op.state.overlapped, &op.state.reported, false)
		count = op.state.reported
		if errors.Is(resultErr, windows.ERROR_IO_INCOMPLETE) {
			count, resultErr = waitPipeIO(handle, listener, op, deadline, observer)
		}
	default:
		resultErr = startErr
	}
	var drainedFailure *pipeIOFailure
	if !deadline.IsZero() && !time.Now().Before(deadline) && !errors.Is(resultErr, windows.ERROR_IO_INCOMPLETE) && !errors.As(resultErr, &drainedFailure) {
		cancelled, cancelResult, cancelErr := op.cancelState()
		if !cancelled {
			cancelResult = "not_requested"
		}
		drain := op.cancelElapsed()
		failure := &pipeIOFailure{phase: phase, cause: context.DeadlineExceeded, deadlineExpired: true,
			cancelResult: cancelResult, cancelErr: cancelErr, completionErr: resultErr, drain: drain}
		logPipeIOCompletion(observer, op, true, cancelResult, cancelErr, resultErr, drain)
		return count, failure
	}
	if resultErr != nil && !errors.Is(resultErr, windows.ERROR_MORE_DATA) {
		resultErr = fmt.Errorf("singleinstance: %s: %w", phase, resultErr)
	}
	if cancelled, cancelResult, cancelErr := op.cancelState(); cancelled {
		var alreadyLogged *pipeIOFailure
		if !errors.As(resultErr, &alreadyLogged) {
			logPipeIOCompletion(observer, op, false, cancelResult, cancelErr, resultErr, op.cancelElapsed())
		}
	} else if resultErr != nil && !errors.Is(resultErr, windows.ERROR_MORE_DATA) && !errors.Is(resultErr, errPipeListenerClosing) {
		var alreadyLogged *pipeIOFailure
		if !errors.As(resultErr, &alreadyLogged) && observer.log != nil {
			if phase == responseDrainPhase && pipePeerEnded(resultErr) {
				observer.log.Debug("single instance pipe drain ended by peer close", "module", "singleinstance",
					"root_key", observer.rootKey, "side", observer.side, "phase", phase,
					"elapsed_ms", time.Since(op.start).Milliseconds(), "bytes", op.state.reported,
					"completion_observed", true, "cause", "peer_closed",
					"error_type", fmt.Sprintf("%T", resultErr), "error", resultErr.Error())
			} else {
				observer.log.Warn("single instance pipe operation failed", "module", "singleinstance",
					"root_key", observer.rootKey, "side", observer.side, "phase", phase,
					"elapsed_ms", time.Since(op.start).Milliseconds(), "bytes", op.state.reported,
					"completion_observed", true, "error_type", fmt.Sprintf("%T", resultErr), "error", resultErr.Error())
			}
		}
	}
	return count, resultErr
}
