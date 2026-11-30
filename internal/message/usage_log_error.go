package message

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// usageLogError marks an error that came from the usage log
// (usage/<YYYY-MM>.jsonl) and not from the provider call: the bookkeeping
// failed, not the turn. Without the mark the classifier sees a dispatch error it
// cannot place and reports "<provider> is unavailable. Check this account's
// provider setup in Admin." for a finished turn whose usage line alone failed
// (gormlin_bugs:434).
type usageLogError struct{ err error }

func (e *usageLogError) Error() string { return e.err.Error() }
func (e *usageLogError) Unwrap() error { return e.err }

func asUsageLogFailure(err error) error {
	if err == nil {
		return nil
	}
	return &usageLogError{err: err}
}

// usageLogFailure rewrites the classifier's provider-flavoured answer when the
// dispatch error carries a usage-log failure. Code and phase stay as classified,
// the way hostSinkFailure (host_sink_error.go) keeps them: the turn's outcome is
// not the usage write, and the operator must see the usage log named, never the
// provider route.
func usageLogFailure(typed seam.TypedError, dispatchErr error) seam.TypedError {
	var usageErr *usageLogError
	if !errors.As(dispatchErr, &usageErr) {
		return typed
	}
	typed.Message = "Gormlin kept the turn, but its usage line could not be written to the usage log: " + usageErr.Error()
	typed.UnderlyingCause = seam.UnderlyingCause{Source: "internal/usage", Type: "usage_log_write_failed", Message: usageErr.Error()}
	return typed
}
