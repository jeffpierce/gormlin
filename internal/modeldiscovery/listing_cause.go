package modeldiscovery

import (
	"errors"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
)

// listingCause keeps the provider listing's own fixed cause instead of
// collapsing it into provider_request_failed: a key rejected during listing
// must surface as credential_rejected, and an answered non-2xx listing keeps
// its HTTP status. Only fixed tokens and numbers leave here, never a body.
func listingCause(err error) (string, bool) {
	var listing *onboardingkey.Error
	if !errors.As(err, &listing) || listing == nil {
		return "", false
	}
	switch listing.Cause {
	case "credential_rejected", "api_key_invalid":
		return "credential_rejected", true
	case "credential_absent":
		return "credential_absent", true
	case "inventory_invalid", "inventory_too_large", "inventory_limit_exceeded":
		return "invalid_inventory", true
	case "provider_unsupported":
		return "discovery_unsupported", true
	case "request_build_failed", "listing_origin_missing":
		// The route's base URL, not its type: no listing request could be built.
		return "listing_request_invalid", true
	case "host_shutting_down":
		return "runtime_closed", true
	case "provider_unavailable":
		if listing.HTTPStatus >= 100 && listing.HTTPStatus <= 599 {
			return "provider_http_" + strconv.Itoa(listing.HTTPStatus), true
		}
		return "provider_unreachable", true
	}
	return "", false
}

// ListingFailureCause is the fixed cause token for one failed route listing,
// the same one the coordinated refresh records, so every listing path names a
// failure identically (provider_http_429, credential_rejected, ...).
func ListingFailureCause(err error) string {
	return classifyRoute(err)
}
