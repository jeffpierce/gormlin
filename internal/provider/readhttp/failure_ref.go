package readhttp

import (
	"errors"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// A caller's own unit (a metadata read) that fails because its GET failed
// names the attempt event that already recorded the failure, with
// diag's SetCauseFrom, so the failure pages once: the caller keeps its true
// outcome and the Recent problems ring folds it into the attempt's row.

// attemptError is an error Do returned after an attempt ran: the same error,
// with the reference to that attempt's written failure event.
type attemptError struct {
	err error
	ref diag.CauseRef
}

func (e *attemptError) Error() string { return e.err.Error() }
func (e *attemptError) Unwrap() error { return e.err }

// ErrorRef is the reference to the failure event of the last attempt behind
// an error Do returned; zero when no attempt ran or its end was not a failure
// an operator sees (diag.Unit.FailureRef).
func ErrorRef(err error) diag.CauseRef {
	var a *attemptError
	if errors.As(err, &a) {
		return a.ref
	}
	return diag.CauseRef{}
}

// FailureRef is the reference to the failure event of the attempt whose
// answer resp is, once resp's body is closed; zero before that, and when the
// attempt's end was not a failure an operator sees (a refusal, a clean read).
func FailureRef(resp *http.Response) diag.CauseRef {
	if resp == nil {
		return diag.CauseRef{}
	}
	body := resp.Body
	if c, ok := body.(*cancellingBody); ok {
		body = c.ReadCloser
	}
	if h, ok := body.(*heldBody); ok {
		return h.unit.FailureRef()
	}
	return diag.CauseRef{}
}

// withRef keeps err as Do's caller sees it, adding the reference to the
// failure event of unit, the attempt that ended with it.
func withRef(err error, unit *diag.Unit) error {
	if err == nil || unit == nil {
		return err
	}
	return &attemptError{err: err, ref: unit.FailureRef()}
}
