//go:build unix

// Package procgroup owns POSIX child process-group creation and termination.
// Persisted callers must pair a leader PID with its exact creation identity.
package procgroup

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"
)

var (
	ErrInvalidGroup  = errors.New("process group ID must be positive")
	ErrGroupSurvived = errors.New("process group survived termination")
)

// Error preserves the operation, exact group and OS cause without process bodies.
type Error struct {
	Operation string
	PGID      int
	Cause     error
}

func (e *Error) Error() string {
	return fmt.Sprintf("process group %s pgid=%d: %v", e.Operation, e.PGID, e.Cause)
}
func (e *Error) Unwrap() error { return e.Cause }

func Attr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

func Alive(pgid int) (bool, error) {
	if pgid <= 0 {
		return false, &Error{"observe", pgid, ErrInvalidGroup}
	}
	err := syscall.Kill(-pgid, 0)
	switch {
	case err == nil, errors.Is(err, syscall.EPERM):
		return true, nil
	case errors.Is(err, syscall.ESRCH):
		return false, nil
	default:
		return false, &Error{"observe", pgid, err}
	}
}

func Signal(pgid int, sig syscall.Signal) error {
	if pgid <= 0 {
		return &Error{"signal", pgid, ErrInvalidGroup}
	}
	if err := syscall.Kill(-pgid, sig); err != nil {
		return &Error{"signal", pgid, err}
	}
	return nil
}

func Kill(pgid int) error {
	err := Signal(pgid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// Terminate bounds even a caller without a deadline. Cancellation skips the
// remaining grace and still requests SIGKILL before reporting surviving members.
func Terminate(ctx context.Context, pgid int, grace time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if grace < 0 {
		grace = 0
	}
	ctx, cancel := context.WithTimeout(ctx, grace+5*time.Second)
	defer cancel()
	alive, err := Alive(pgid)
	if err != nil || !alive {
		return err
	}
	termErr := Signal(pgid, syscall.SIGTERM)
	if errors.Is(termErr, syscall.ESRCH) {
		return nil
	}
	deadline := time.NewTimer(grace)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for termErr == nil {
		alive, err = Alive(pgid)
		if err != nil || !alive {
			return err
		}
		select {
		case <-tick.C:
			continue
		case <-deadline.C:
		case <-ctx.Done():
		}
		break
	}
	if err := Kill(pgid); err != nil {
		return errors.Join(termErr, err, &Error{"terminate", pgid, ErrGroupSurvived})
	}
	for {
		alive, err = Alive(pgid)
		if err != nil || !alive {
			return err
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return &Error{"terminate", pgid, errors.Join(ErrGroupSurvived, ctx.Err())}
		}
	}
}
