package providerhost

import (
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateCompatRouteSettings is the one gate for an OpenAI-compatible route's
// settings: they must decode strictly and name the same base URL the request
// states, so the stored record and the enrolled endpoint cannot disagree.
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
	return nil
}
