package jobcontrol

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var errOwnedProcessCallPanicked = errors.New("owned process operation panicked; outcome is unconfirmed")

type ownedProcessPanic struct {
	operation string
	value     any // retained locally; never rendered into logs or durable text
}

func (p *ownedProcessPanic) Error() string {
	return p.operation + ": " + errOwnedProcessCallPanicked.Error()
}
func (p *ownedProcessPanic) Unwrap() []error {
	if cause, ok := p.value.(error); ok {
		return []error{errOwnedProcessCallPanicked, cause}
	}
	return []error{errOwnedProcessCallPanicked}
}

func terminationRequestUnconfirmed(err error) bool {
	return errors.Is(err, errOwnedProcessCallPanicked) || errors.Is(err, seam.ErrJobProcessTerminateUnconfirmed)
}

// The native adapter records its request before diagnostics. A panic may be
// after that effect, so the owner keeps the cause and reports the request as
// unconfirmed; the next stop sends it again (terminating twice is harmless).
func terminateOwned(ctx context.Context, process seam.JobProcess) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = &ownedProcessPanic{operation: "terminate", value: value}
		}
	}()
	return process.Terminate(ctx)
}

func closeOwned(process seam.JobProcess) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = &ownedProcessPanic{operation: "close", value: value}
		}
	}()
	return process.Close()
}

func retainCloseFailure(e *execution, err error) {
	if err == nil {
		return
	}
	if e.cleanupCloseErr == nil {
		e.cleanupCloseErr = err
		return
	}
	// Keep the first exact cause and any later transition to a permanently
	// unresolved reader or panic; repeated identical failures do not grow it.
	if (errors.Is(err, errOwnedProcessCallPanicked) && !errors.Is(e.cleanupCloseErr, errOwnedProcessCallPanicked)) ||
		(errors.Is(err, seam.ErrJobProcessReaderCloseUnconfirmed) && !errors.Is(e.cleanupCloseErr, seam.ErrJobProcessReaderCloseUnconfirmed)) {
		e.cleanupCloseErr = errors.Join(e.cleanupCloseErr, err)
	}
}

// Diagnostics are downstream of retained process evidence. A handler panic
// must not erase that evidence or terminate the owning goroutine.
func (a *Authority) recordProcessError(e *execution, phase string, err error) {
	defer func() { _ = recover() }()
	a.recordError(e, phase, err)
}
