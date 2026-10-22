package onboardingkey

import (
	"context"
	"errors"
	"fmt"
)

type Error struct {
	Cause, Message string
	// HTTPStatus is the provider's non-2xx status when the listing got an
	// answer; 0 when no HTTP status was observed. It is a number, never a body.
	HTTPStatus int
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return e.Cause
}
func invalid(cause string) error {
	return &Error{Cause: cause, Message: fmt.Sprintf("API-key onboarding is unavailable (%s).", cause)}
}

// unavailableStatus is provider_unavailable that keeps the observed status.
func unavailableStatus(status int) error {
	err := invalid("provider_unavailable").(*Error)
	err.HTTPStatus = status
	return err
}

func terminalCause(err error) string {
	var typed *Error
	if errors.As(err, &typed) && typed.Cause != "" {
		return typed.Cause
	}
	if errors.Is(err, context.Canceled) {
		return "request_cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "request_timeout"
	}
	return "provider_unavailable"
}
