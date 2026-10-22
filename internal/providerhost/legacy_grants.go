package providerhost

import (
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Restoring a missing legacy source preserves a surviving reference and its
// exact grants. ReadEnrollmentState owns the consistent nonsecret observation.
func retainLegacyGrants(command *provideractivation.ProviderCommand, plan *credentialauthority.ActivationPlan, ref providerconfig.CredentialReference, state credentialauthority.EnrollmentState) error {
	for _, route := range command.Config.Desired.Routes {
		if route.CredentialID != ref.ID || !route.Enabled {
			continue
		}
		for _, mode := range route.Modes {
			use, found := credentialUse(ref.Uses, route.ID, mode)
			if !found {
				return startupError(seam.CodeCredentialWrongLane, "legacy_grant_identity_unavailable", "The legacy route's exact credential grant is unavailable.")
			}
			revision := int64(0)
			for _, grant := range state.Grants {
				if grant.RouteInstanceID == route.ID && grant.RouteTypeID == route.TypeID && grant.Mode == mode && grant.ExpectedCredentialClass == use.ExpectedCredentialClass && grant.Revision > 0 {
					revision = grant.Revision
					break
				}
			}
			if revision == 0 {
				return startupError(seam.CodeCredentialWrongLane, "legacy_grant_identity_unavailable", "The legacy route's exact credential grant is unavailable.")
			}
			if command.RouteGrantRevisions[route.ID] == nil {
				command.RouteGrantRevisions[route.ID] = map[seam.ExecutionMode]int64{}
			}
			command.RouteGrantRevisions[route.ID][mode] = revision
			if plan.Target.RouteInstanceID == route.ID && plan.Target.Mode == mode {
				plan.Target.ExpectedGrantRevision = revision
			}
			for _, binding := range command.Config.Desired.Bindings {
				if binding.RouteID == route.ID && binding.Mode == mode {
					command.GrantRevisions[binding.ID] = revision
				}
			}
		}
	}
	return nil
}
