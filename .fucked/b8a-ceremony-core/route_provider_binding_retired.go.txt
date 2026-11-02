package bridge

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The v1 wire schemas remain registered so an accepted historical command can
// be replayed. Only the provider authority knows whether its exact intent was
// accepted, and its refusal names the v2 replacement path to the operator.
func retiredBindingMessage(err error) (string, bool) {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type == "binding_creation_retired" {
		return typed.Message, true
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil && pointer.UnderlyingCause.Type == "binding_creation_retired" {
		return pointer.Message, true
	}
	return "", false
}
