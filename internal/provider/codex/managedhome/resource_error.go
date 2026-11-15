package managedhome

import (
	"context"
	"errors"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Keep the actionable OS cause available without putting a path/body in Error.
type resourceError struct {
	typed seam.TypedError
	cause error
}

func (e *resourceError) Error() string   { return e.typed.Error() }
func (e *resourceError) Unwrap() []error { return []error{e.typed, e.cause} }

func resourceCause(reason string, cause error) error {
	return &resourceError{resourceFailure(reason).(seam.TypedError), cause}
}

func resourceRetry(reason string, cause error) error {
	typed := resourceFailure(reason).(seam.TypedError)
	typed.Retryability = seam.RetrySafeAfterBackoff
	typed.Resumption = seam.ResumptionResumeExisting
	typed.Presentation = seam.PresentationTransient
	return &resourceError{typed, cause}
}

func (m *Manager) logLockFailure(h *Home, err error) {
	var typed seam.TypedError
	cause := "home_lock_unavailable"
	if errors.As(err, &typed) {
		cause = typed.UnderlyingCause.Type
	}
	var errno syscall.Errno
	_ = errors.As(err, &errno)
	m.log.Warn("managed native home lock unavailable", "receipt", true,
		"home_id", h.affinity.HomeID, "cause_type", cause, "errno", int(errno), "os_cause", errno.Error(), "effect", "turn on this home fails until the lock is available")
}

func (m *Manager) logInitialization(h *Home, phase, result string, err error) {
	cause := ""
	var typed seam.TypedError
	if errors.As(err, &typed) {
		cause = typed.UnderlyingCause.Type
	} else if errors.Is(err, context.Canceled) {
		cause = "preparation_cancelled"
	} else if errors.Is(err, context.DeadlineExceeded) {
		cause = "preparation_deadline"
	}
	var errno syscall.Errno
	_ = errors.As(err, &errno)
	args := []any{"receipt", true, "account_id", h.affinity.AccountID,
		"home_id", h.affinity.HomeID, "actual_home_id", h.storageID(),
		"phase", phase, "result", result, "cause_type", cause, "errno", int(errno)}
	if err != nil {
		m.log.Warn("managed native home initialization", args...)
	} else {
		m.log.Info("managed native home initialization", args...)
	}
}
