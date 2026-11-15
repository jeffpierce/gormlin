package conversation

import (
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A job producer uses the accepted route-model coordinate directly. A blank
// legacy binding ID cannot be looked up as a saved provider binding.
func compareAcceptedRouteModel(accepted seam.Accepted, usage seam.UsageAttribution) error {
	choice := accepted.SelectedRouteModel
	if choice == nil || !choice.RouteModelIntent.Complete() || !choice.ProvenanceValid() ||
		choice.BindingProjection() != accepted.SelectedBinding ||
		usage.SelectedBinding != accepted.SelectedBinding ||
		choice.ConfigurationRevision == 0 || accepted.ConfigRevision.String() != strconv.FormatUint(choice.ConfigurationRevision, 10) ||
		!sameRouteModelIdentity(choice, usage.SelectedRouteModel) {
		return admissionConflict("job_source_route_model", "The producing route and model differ from accepted authority.")
	}
	// Acceptance captured the catalog join before the provider boundary. The
	// old configuration is not retained, and a later save must not invalidate
	// this evidence. Check the payer against both the coordinate and usage.
	if accepted.ProviderSnapshot == nil ||
		accepted.ProviderSnapshot.Metadata.BillingLaneID != string(choice.BillingLaneID) ||
		accepted.ProviderSnapshot.Metadata != usage.Metadata ||
		accepted.ProviderSnapshot.CredentialReferenceID != choice.CredentialReference ||
		accepted.ProviderSnapshot.CredentialGeneration != choice.CredentialGeneration ||
		usage.CredentialReferenceID != choice.CredentialReference ||
		usage.CredentialGeneration != choice.CredentialGeneration {
		return admissionConflict("job_source_route_authority", "The producing route, credential, or payer differs from accepted authority.")
	}
	return nil
}
