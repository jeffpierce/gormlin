package anthropic

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// preflightError is a named encoder refusal that keeps the encoder's own error
// beneath it: errors.As finds the *provider.RequestRefusal the message
// authority reads, and the original error (and any type it wraps) is not
// rebuilt into a string.
type preflightError struct {
	named *provider.RequestRefusal
	err   error
}

func (e *preflightError) Error() string   { return e.named.Error() }
func (e *preflightError) Unwrap() []error { return []error{e.named, e.err} }

// typedCause names a typed failure by its own cause, keeping the full error
// text in the chain so no part of it is dropped. Every error this package
// returns words itself without the response body (providerError.Error,
// SSEProviderError carries only a bounded type token).
func typedCause(typed seam.TypedError, err error, phase seam.Phase) seam.Cause {
	c := provider.DurableCause(typed)
	if c.Phase == "" {
		c.Phase = phase
	}
	if err != nil && err.Error() != c.Detail {
		c.Chain = append(c.Chain, err.Error())
	}
	return c
}

// setTypedCause records typed as u's cause and marks the end operator-actionable
// when its presentation asks for operator attention.
func setTypedCause(u *diag.Unit, typed seam.TypedError, err error, phase seam.Phase) {
	u.SetCause(typedCause(typed, err, phase))
	if typed.Presentation == seam.PresentationOperatorAttention {
		u.MarkOperatorActionable()
	}
}

// setErrorCause records err's typed failure on u when the chain carries one;
// otherwise the unit derives its cause from err when it ends.
func setErrorCause(u *diag.Unit, err error, phase seam.Phase) {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		setTypedCause(u, typed, err, phase)
	}
}

// noteUsageFailure keeps a failed usage write on the attempt's event beside
// whatever cause the provider's answer set: it is a separate durable write, a
// lost usage record that nothing retries, so the end is one an operator acts on.
// c is the cause already set on u (zero when u derives its own); the failure is
// added to its chain.
func noteUsageFailure(u *diag.Unit, c seam.Cause, observeErr error) {
	if observeErr == nil {
		return
	}
	u.Set("usage_observation_error", observeErr.Error())
	u.MarkOperatorActionable()
	if !c.IsZero() {
		c.Chain = append(append([]string(nil), c.Chain...), "usage_observation_error: "+observeErr.Error())
		u.SetCause(c)
	}
}
