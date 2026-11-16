package providerhost

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateCompatRouteSettings is the one gate for an OpenAI-compatible route's
// settings: they must decode strictly and name the same base URL the request
// states, so the stored record and the enrolled endpoint cannot disagree. An
// enrollment is a new save, so the price rule applies
// (providerconfig ValidateForSave): a host that is not on this computer is
// refused without a price.
func validateCompatRouteSettings(compat bool, r seam.ProviderEnrollment) error {
	if !compat {
		return nil
	}
	settings, err := providerconfig.DecodeCompatSettings(r.RouteSettings)
	if err != nil {
		return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_route_settings_invalid")
	}
	if settings.BaseURL != r.BaseURL {
		return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_endpoint_invalid")
	}
	if err := settings.ValidateForSave(); errors.Is(err, providerconfig.ErrCompatPriceRequired) {
		return enrollmentError(seam.CodeProtocolUnqualified, providerconfig.CompatPriceRequiredCause)
	}
	return nil
}
