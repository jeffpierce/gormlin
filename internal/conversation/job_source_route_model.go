package conversation

import (
	"strconv"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A job producer uses the accepted route-model coordinate directly. A blank
// legacy binding ID cannot be looked up as a saved provider binding.
func compareAcceptedRouteModel(saved config.Config, accepted seam.Accepted, usage seam.UsageAttribution) error {
	choice := accepted.SelectedRouteModel
	if choice == nil || !choice.RouteModelIntent.Complete() || !choice.ProvenanceValid() ||
		choice.BindingProjection() != accepted.SelectedBinding ||
		choice.ConfigurationRevision == 0 || accepted.ConfigRevision.String() != strconv.FormatUint(choice.ConfigurationRevision, 10) ||
		!sameRouteModelIdentity(choice, usage.SelectedRouteModel) {
		return admissionConflict("job_source_route_model", "The producing route and model differ from accepted authority.")
	}
	metadata, err := config.RouteModelMetadata(saved, choice.RouteModelIntent)
	if err != nil || metadata != usage.Metadata || accepted.ProviderSnapshot == nil ||
		accepted.ProviderSnapshot.Metadata != metadata ||
		accepted.ProviderSnapshot.CredentialReferenceID != choice.CredentialReference ||
		accepted.ProviderSnapshot.CredentialGeneration != choice.CredentialGeneration ||
		usage.CredentialReferenceID != choice.CredentialReference ||
		usage.CredentialGeneration != choice.CredentialGeneration {
		return admissionConflict("job_source_route_authority", "The producing route, credential, or payer differs from accepted authority.")
	}
	return nil
}
