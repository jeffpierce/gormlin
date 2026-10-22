package credentialauthority

import (
	"errors"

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
	default:
		return "source_observation_failed"
	}
}
