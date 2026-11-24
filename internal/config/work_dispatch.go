package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/credentialclass"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ValidateWorkDispatch qualifies the provider coordinates captured by a
// trusted work acceptance against one live provider snapshot. The accepted
// revision identifies the original admission and remains part of its receipt.
func (a *Authority) ValidateWorkDispatch(_ context.Context, expectedRevision uint64, intent seam.WorkBindingIntent, accepted seam.Accepted) error {
	if a == nil || a.homes == nil {
		return workBindingMismatch("binding_authority_unavailable")
	}
	snapshot, err := a.activeSnapshot()
	if err != nil {
		return err
	}
	if err := validateWorkBinding(snapshot, intent); err != nil {
		return err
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
	if a.log != nil {
		a.log.Debug("config: work dispatch qualified", "module", "config", "receipt", true,
			"operation_id", accepted.OperationID, "planned_config_revision", expectedRevision,
			"accepted_config_revision", accepted.ConfigRevision.String(), "current_config_revision", snapshot.Revision,
			"model_binding_id", accepted.SelectedBinding.ModelBindingID,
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
