package ollama

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// usageWriteError marks a usage record that could not be written. The write is
// independent of Ollama's answer, so it survives whatever ended the attempt:
// the attempt's event names it and an operator acts on it, since nothing
// retries a lost usage record. Its text is the store's own.
type usageWriteError struct{ err error }

func (e *usageWriteError) Error() string { return e.err.Error() }
func (e *usageWriteError) Unwrap() error { return e.err }

// noteUsageWriteFailure records on u a usage write that failed anywhere in the
// attempt (send failure, HTTP rejection, decode, overflow); the cause each path
// set keeps it in its chain where that path words its own cause.
func noteUsageWriteFailure(u *diag.Unit, err error) {
	var usage *usageWriteError
	if !errors.As(err, &usage) {
		return
	}
	u.Set("usage_observation_error", usage.Error())
	u.MarkOperatorActionable()
}
