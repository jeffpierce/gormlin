package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

func acceptedProviderValidationAttribution(actual seam.UsageAttribution, accepted seam.Accepted) (seam.UsageAttribution, error) {
	if accepted.ProviderSnapshot == nil || accepted.ProviderSnapshot.CredentialReferenceID == "" || accepted.ProviderSnapshot.CredentialGeneration <= 0 {
		return actual, admissionConflict("job_source_provider_snapshot", "The accepted provider snapshot is unavailable for continuation qualification.")
	}
	validation := actual
	validation.RequestedBinding = accepted.SelectedBinding
	validation.SelectedBinding = accepted.SelectedBinding
	validation.SelectedRouteModel = seam.CloneRouteModelCoordinate(accepted.SelectedRouteModel)
	validation.Metadata = accepted.ProviderSnapshot.Metadata
	validation.CredentialReferenceID = accepted.ProviderSnapshot.CredentialReferenceID
	validation.CredentialGeneration = accepted.ProviderSnapshot.CredentialGeneration
	return validation, nil
}
