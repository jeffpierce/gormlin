//go:build windows

package singleinstance

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"golang.org/x/sys/windows"
)

type pipeIOFailure struct {
	phase           string
	cause           error
	deadlineExpired bool
	cancelResult    string
	cancelErr       error
	completionErr   error
	drain           time.Duration
}

func (e *pipeIOFailure) Error() string {
	if e.deadlineExpired {
		if e.cancelResult == "not_requested" {
			return fmt.Sprintf("singleinstance: %s deadline expired; I/O completion was observed after the budget without cancellation (completion: %v)", e.phase, e.completionErr)
		}
		return fmt.Sprintf("singleinstance: %s deadline expired; cancellation result %s; completion observed after %s drain (cancel error: %v; completion: %v)", e.phase, e.cancelResult, e.drain, e.cancelErr, e.completionErr)
	}
	return fmt.Sprintf("singleinstance: %s could not complete; cancellation result %s; completion observed after %s drain (cause: %v; cancel error: %v; completion: %v)", e.phase, e.cancelResult, e.drain, e.cause, e.cancelErr, e.completionErr)
}

func (e *pipeIOFailure) Unwrap() error { return e.cause }

func waitPipeIO(handle windows.Handle, listener *pipeListener, op *pipeIOOperation, deadline time.Time, observer pipeIOObserver) (uint32, error) {
	for {
		waitMilliseconds, expired := pipeWaitMilliseconds(deadline)
		if expired {
			return cancelAndDrainPipeIO(handle, listener, op, observer, context.DeadlineExceeded, true)
		}
		waitResult, waitErr := windows.WaitForSingleObject(op.event, waitMilliseconds)
		if waitErr != nil {
			return cancelAndDrainPipeIO(handle, listener, op, observer, fmt.Errorf("wait for completion: %w", waitErr), false)
		}
		switch waitResult {
		case windows.WAIT_OBJECT_0:
			resultErr := windows.GetOverlappedResult(handle, &op.state.overlapped, &op.state.reported, false)
			count := op.state.reported
			if errors.Is(resultErr, windows.ERROR_IO_INCOMPLETE) {
				time.Sleep(time.Millisecond)
				continue
			}
			return count, resultErr
		case uint32(windows.WAIT_TIMEOUT):
			if deadline.IsZero() {
				return cancelAndDrainPipeIO(handle, listener, op, observer,
					errors.New("unexpected timeout on unbounded completion wait"), false)
			}
			if time.Now().Before(deadline) {
				continue
			}
			return cancelAndDrainPipeIO(handle, listener, op, observer, context.DeadlineExceeded, true)
		default:
			return cancelAndDrainPipeIO(handle, listener, op, observer,
				fmt.Errorf("unexpected completion wait result %d", waitResult), false)
		}
	}
}

func cancelAndDrainPipeIO(handle windows.Handle, listener *pipeListener, op *pipeIOOperation, observer pipeIOObserver, cause error, deadlineExpired bool) (uint32, error) {
	var cancelErr error
	if listener != nil {
		cancelErr = listener.cancelOperation(op)
	} else {
		cancelErr = windows.CancelIoEx(handle, &op.state.overlapped)
		op.recordCancel(cancelErr)
	}
	if errors.Is(cancelErr, windows.ERROR_NOT_FOUND) {
		cancelErr = nil
	}
	_, cancelResult, recordedCancelErr := op.cancelState()
	requestAttrs := []any{"module", "singleinstance", "root_key", observer.rootKey, "side", observer.side,
		"phase", op.phase, "elapsed_ms", time.Since(op.start).Milliseconds(),
		"cancel_requested", true, "cancel_result", cancelResult, "completion_observed", false,
		"deadline_expired", deadlineExpired}
	if recordedCancelErr != nil {
		requestAttrs = append(requestAttrs, "cancel_error_type", fmt.Sprintf("%T", recordedCancelErr), "cancel_error", recordedCancelErr.Error())
	}
	requestLevel := slog.LevelInfo
	requestMessage := "single instance pipe cancellation requested"
	if deadlineExpired {
		requestLevel = slog.LevelWarn
		requestMessage = "single instance pipe deadline expired; cancellation requested"
	}
	if observer.log != nil {
		observer.log.Log(context.Background(), requestLevel, requestMessage, requestAttrs...)
	}
	count, completionErr := waitPipeCompletion(handle, op)
	drain := op.cancelElapsed()
	_, cancelResult, recordedCancelErr = op.cancelState()
	failure := &pipeIOFailure{
		phase: op.phase, cause: cause, deadlineExpired: deadlineExpired,
		cancelResult: cancelResult, cancelErr: recordedCancelErr, completionErr: completionErr, drain: drain,
	}
	logPipeIOCompletion(observer, op, deadlineExpired, cancelResult, recordedCancelErr, completionErr, drain)
	return count, failure
}

func waitPipeCompletion(handle windows.Handle, op *pipeIOOperation) (uint32, error) {
	for {
		waitResult, waitErr := windows.WaitForSingleObject(op.event, windows.INFINITE)
		if waitErr == nil && waitResult == windows.WAIT_OBJECT_0 {
			resultErr := windows.GetOverlappedResult(handle, &op.state.overlapped, &op.state.reported, false)
			count := op.state.reported
			if !errors.Is(resultErr, windows.ERROR_IO_INCOMPLETE) {
				return count, resultErr
			}
			resultErr = windows.GetOverlappedResult(handle, &op.state.overlapped, &op.state.reported, true)
			count = op.state.reported
			if !errors.Is(resultErr, windows.ERROR_IO_INCOMPLETE) {
				return count, resultErr
			}
		} else {
			resultErr := windows.GetOverlappedResult(handle, &op.state.overlapped, &op.state.reported, true)
			count := op.state.reported
			if !errors.Is(resultErr, windows.ERROR_IO_INCOMPLETE) {
				return count, resultErr
			}
		}
		time.Sleep(time.Millisecond)
	}
}

func logPipeIOCompletion(observer pipeIOObserver, op *pipeIOOperation, deadlineExpired bool, cancelResult string, cancelErr, completionErr error, drain time.Duration) {
	if observer.log == nil {
		return
	}
	level := slog.LevelInfo
	message := "single instance pipe operation completion observed"
	if deadlineExpired {
		level = slog.LevelWarn
		message = "single instance pipe operation deadline expired"
	} else if cancelResult == "requested" {
		message = "single instance pipe operation cancelled and completion observed"
	}
	attrs := []any{
		"module", "singleinstance", "root_key", observer.rootKey, "side", observer.side,
		"phase", op.phase, "elapsed_ms", time.Since(op.start).Milliseconds(), "bytes", op.state.reported,
		"completion_wait_ms", drain.Milliseconds(), "completion_observed", true,
		"cancel_requested", cancelResult != "" && cancelResult != "operation_completed" && cancelResult != "not_requested", "cancel_result", cancelResult,
		"deadline_expired", deadlineExpired,
	}
	if cancelErr != nil {
		attrs = append(attrs, "cancel_error_type", fmt.Sprintf("%T", cancelErr), "cancel_error", cancelErr.Error())
	}
	if completionErr != nil && !errors.Is(completionErr, windows.ERROR_OPERATION_ABORTED) {
		attrs = append(attrs, "completion_error_type", fmt.Sprintf("%T", completionErr), "completion_error", completionErr.Error())
	}
	observer.log.Log(context.Background(), level, message, attrs...)
}
