package message

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// hostSinkError marks an error that came from Gormlin's own stream sink
// (sequence check, transcript/frame write, journal append) rather than from
// the provider call. The adapter returns it wrapped inside its own error, so
// the operator must see Gormlin's cause, never "<provider> is unavailable".
type hostSinkError struct{ err error }

func (e *hostSinkError) Error() string { return e.err.Error() }
func (e *hostSinkError) Unwrap() error { return e.err }

func asHostSink(err error) error {
	if err == nil {
		return nil
	}
	return &hostSinkError{err: err}
}

// hostSinkFailure rewrites the classifier's provider-flavoured answer when the
// dispatch error originated in Gormlin's own sink. Code, phase and retryability
// stay as classified (a provider effect may still have happened); the message
// and cause name what actually failed.
func hostSinkFailure(typed seam.TypedError, dispatchErr error) seam.TypedError {
	var sink *hostSinkError
	if !errors.As(dispatchErr, &sink) {
		return typed
	}
	typed.Message = "Gormlin could not record the model's response: " + sink.Error()
	typed.UnderlyingCause = seam.UnderlyingCause{Source: "internal/message", Type: "host_sink_error", Message: sink.Error()}
	return typed
}
