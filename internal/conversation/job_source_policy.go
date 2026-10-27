package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func qualifyJobProducerExecutor(ctx context.Context, _ *ledger.WriteTx, store *Store, hostID seam.OpaqueID, operationID seam.OpaqueID, original seam.SurfaceEndpoint) error {
	claimed, exists, err := policyExecutionEndpointTx(ctx, nil, operationID)
	if err != nil {
		return err
	}
	if !exists || claimed.HostID != hostID {
		return admissionConflict("job_source_host", "The job producer host differs from accepted provenance without a matching executor claim.")
	}
	if err := store.requireCurrentPolicyExecutorTx(ctx, nil, operationID); err != nil {
		return err
	}
	if claimed.PrincipalID != original.PrincipalID {
		return admissionConflict("job_source_host", "The current executor claim has a different accepted principal.")
	}
	return nil
}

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
