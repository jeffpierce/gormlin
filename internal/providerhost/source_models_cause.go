package providerhost

import (
	"context"
	"errors"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// sourceModelsCause maps a listing failure onto the closed cause vocabulary. A
// cancellation or deadline is provider-unavailable and asserts nothing about the
// credential. No error text reaches the reply.
func sourceModelsCause(ctx context.Context, err error) seam.SourceModelsCause {
	if ctx != nil && ctx.Err() != nil {
		return seam.SourceModelsCauseProviderUnavailable
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return seam.SourceModelsCauseProviderUnavailable
	}
	var listing *sourceModelsListingError
	if errors.As(err, &listing) {
		return listing.cause
	}
	var signIn *signInListingError
	if errors.As(err, &signIn) {
		return signIn.cause
	}
	var typed *onboardingkey.Error
	if errors.As(err, &typed) {
		switch typed.Cause {
		case "credential_absent":
			return seam.SourceModelsCauseCredentialAbsent
		case "credential_rejected":
			return seam.SourceModelsCauseCredentialRejected
		case "inventory_invalid", "inventory_too_large":
			return seam.SourceModelsCauseInventoryInvalid
		case "provider_unsupported":
			return seam.SourceModelsCauseUnsupported
		}
	}
	var status interface{ Status() int }
	if errors.As(err, &status) && (status.Status() == http.StatusUnauthorized || status.Status() == http.StatusForbidden) {
		return seam.SourceModelsCauseCredentialRejected
	}
	return seam.SourceModelsCauseProviderUnavailable
}
