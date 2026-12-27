package credentialauthority

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// sourceObservationFailure keeps the source adapter's bounded, allowlisted
// cause while retaining the caller's existing failure ownership and code. Raw
// adapter errors and unknown typed causes deliberately collapse to the stable
// generic kind.
func sourceObservationFailure(err error) string {
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil {
		return allowlistedObservationCause(*pointer)
	}
	var value seam.TypedError
	if errors.As(err, &value) {
		return allowlistedObservationCause(value)
	}
	return "source_observation_failed"
}

func allowlistedObservationCause(err seam.TypedError) string {
	if err.Code != seam.CodeCredentialUnavailable {
		return "source_observation_failed"
	}
	switch err.UnderlyingCause.Type {
	case "vendor_refresh_required":
		return "credential_refresh_required"
	case "credential_snapshot_unavailable":
		return "credential_source_unavailable"
	case ollamalocal.Cause:
		return ollamalocal.Cause
	default:
		return "source_observation_failed"
	}
}

// sourceObservationError is the unavailable failure of a source the adapter
// could not observe. Its code and type stay the allowlisted kind
// (sourceObservationFailure); the adapter's own cause rides along in its
// message and cause chain (withSourceCause), so a log line that names this
// failure says what the adapter saw, not only source_observation_failed.
func sourceObservationError(err error) error {
	failure := unavailableFailure(sourceObservationFailure(err)).(*AuthorityError)
	failure.Typed = withSourceCause(failure.Typed, err)
	return failure
}

// withSourceCause adds the adapter's cause (sourceCause) to typed's message
// and cause chain.
func withSourceCause(typed seam.TypedError, err error) seam.TypedError {
	cause := sourceCause(err)
	if cause == "" {
		return typed
	}
	typed.Message += " (source said " + cause + ")"
	typed.UnderlyingCause.CauseChain = append(typed.UnderlyingCause.CauseChain, "source_cause="+cause)
	return typed
}

// sourceCause is an adapter error's bounded cause: its typed source and type
// (such as credentialsource.provider-http/cloud_disabled), its code when it
// has no type, or a raw error's Go type, never a raw error's text.
func sourceCause(err error) string {
	if err == nil {
		return ""
	}
	var typed seam.TypedError
	var pointer *seam.TypedError
	switch {
	case errors.As(err, &pointer) && pointer != nil:
		typed = *pointer
	case errors.As(err, &typed):
	default:
		return safeLogID(fmt.Sprintf("%T", err))
	}
	if typed.UnderlyingCause.Type == "" {
		return safeLogID(string(typed.Code))
	}
	return safeLogID(typed.UnderlyingCause.Source + "/" + typed.UnderlyingCause.Type)
}
