package config

import (
	"context"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/credentialclass"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ValidateWorkDispatch qualifies the provider coordinates captured by a
// trusted work acceptance against the same active configuration revision and
// desired binding used by admission. It is metadata-only: no credential
// source, provider, filesystem, or runtime work is performed here.
func (a *Authority) ValidateWorkDispatch(ctx context.Context, tx *ledger.WriteTx, expectedRevision uint64, intent seam.WorkBindingIntent, accepted seam.Accepted) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := a.ValidateWorkBinding(ctx, tx, expectedRevision, intent); err != nil {
		return err
	}
	canonicalRevision := strconv.FormatUint(expectedRevision, 10)
	if expectedRevision == 0 || accepted.ConfigRevision.String() != canonicalRevision {
		return workBindingMismatch("dispatch_config_revision")
	}
	if accepted.State != seam.AcceptanceAccepted {
		return workBindingMismatch("dispatch_acceptance_state")
	}
	if !sameWorkBinding(intent, accepted.SelectedBinding) {
		return workBindingMismatch("dispatch_selected_binding")
	}
	if accepted.SelectedBinding.RouteGeneration <= 0 {
		return workBindingMismatch("dispatch_route_generation")
	}
	snapshot, err := a.revisionSnapshot(expectedRevision)
	if err != nil {
		return err
	}
	metadata, err := BindingMetadata(snapshot.Config, accepted.SelectedBinding)
	if err != nil {
		return workBindingMismatch("dispatch_binding_metadata")
	}
	provider := accepted.ProviderSnapshot
	if provider == nil {
		return workBindingMismatch("dispatch_provider_snapshot_missing")
	}
	if provider.CredentialReferenceID != intent.CredentialReferenceID {
		return workBindingMismatch("dispatch_credential_reference")
	}
	if provider.CredentialGeneration <= 0 {
		return workBindingMismatch("dispatch_credential_generation")
	}
	if provider.Metadata != metadata {
		return workBindingMismatch("dispatch_binding_metadata_changed")
	}
	qualification, known := credentialclass.Lookup(metadata.ConfiguredAuthSource)
	if !known || provider.EffectiveAuthClass != qualification.ExpectedAuthClass {
		return workBindingMismatch("dispatch_auth_class")
	}
	if a != nil && a.log != nil {
		a.log.Debug("config: work dispatch qualified", "module", "config", "receipt", true,
			"config_revision", expectedRevision, "model_binding_id", accepted.SelectedBinding.ModelBindingID,
			"route_instance_id", accepted.SelectedBinding.RouteInstanceID, "route_generation", accepted.SelectedBinding.RouteGeneration,
			"credential_reference_id", provider.CredentialReferenceID, "credential_generation", provider.CredentialGeneration,
			"outcome", "qualified")
	}
	return nil
}

func sameWorkBinding(intent seam.WorkBindingIntent, selected seam.BindingCoordinate) bool {
	return selected.ModelBindingID == intent.ModelBindingID &&
		selected.AccountID == intent.AccountID &&
		selected.RouteInstanceID == intent.RouteInstanceID &&
		selected.RouteTypeID == intent.RouteTypeID &&
		selected.VendorModelID == intent.VendorModelID &&
		selected.ExecutionMode == intent.ExecutionMode
}
