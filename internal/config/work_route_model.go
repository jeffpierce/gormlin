package config

import (
	"context"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ValidateWorkRouteModel joins a retained work choice to the saved provider
// graph against the live configuration. A retained coordinate is historical provenance;
// a future dispatch resolves its stable selection against current runtime state.
func (a *Authority) ValidateWorkRouteModel(_ context.Context, revision uint64, choice seam.RouteModelCoordinate) error {
	if a == nil || a.homes == nil ||
		!choice.ProvenanceValid() {
		return workRouteModelMismatch("work_route_model_shape")
	}
	snapshot, err := a.activeSnapshot()
	if err != nil {
		return err
	}
	current, err := ResolveRouteModelIntent(snapshot, choice.RouteModelIntent)
	if err != nil {
		return workRouteModelMismatch("work_route_model_config")
	}
	if _, err := RouteModelMetadata(snapshot.Config, current); err != nil {
		return workRouteModelMismatch("work_route_model_config")
	}
	if a.log != nil {
		a.log.Debug("config: retained work route resolved", "module", "config",
			"route_instance_id", current.RouteInstanceID, "vendor_model_id", current.VendorModelID,
			"billing_lane_id", current.BillingLaneID, "observed_config_revision", choice.ConfigurationRevision,
			"current_config_revision", snapshot.Revision, "observed_route_generation", choice.RouteGeneration,
			"current_route_generation", current.RouteGeneration)
	}
	return nil
}

func (a *Authority) ValidateWorkRouteModelDispatch(_ context.Context, _ uint64, choice seam.RouteModelCoordinate, accepted seam.Accepted) error {
	if a == nil || a.homes == nil || !choice.ProvenanceValid() {
		return workRouteModelMismatch("work_route_model_shape")
	}
	snapshot, err := a.activeSnapshot()
	if err != nil {
		return err
	}
	current, err := ResolveRouteModelIntent(snapshot, choice.RouteModelIntent)
	if err != nil {
		return workRouteModelMismatch("work_route_model_config")
	}
	metadata, err := RouteModelMetadata(snapshot.Config, current)
	if err != nil {
		return workRouteModelMismatch("work_route_model_metadata")
	}
	selected := accepted.SelectedRouteModel
	if accepted.State != seam.AcceptanceAccepted || selected == nil || !selected.RouteModelIntent.Complete() || !selected.ProvenanceValid() ||
		accepted.ConfigRevision.String() != strconv.FormatUint(selected.ConfigurationRevision, 10) ||
		!seam.SameRouteModelSelection(selected.RouteModelIntent, current) ||
		selected.RouteGeneration != current.RouteGeneration ||
		selected.CredentialReference != current.CredentialReference ||
		accepted.SelectedBinding != selected.BindingProjection() || accepted.ProviderSnapshot == nil ||
		!sameRequestMetadata(snapshot.Config, string(current.RouteInstanceID), metadata, accepted.ProviderSnapshot.Metadata) ||
		accepted.ProviderSnapshot.CredentialReferenceID != selected.CredentialReference ||
		accepted.ProviderSnapshot.CredentialGeneration != selected.CredentialGeneration {
		return workRouteModelMismatch("work_route_model_dispatch")
	}
	if a.log != nil {
		a.log.Debug("config: work route dispatch qualified", "module", "config",
			"operation_id", accepted.OperationID, "route_instance_id", current.RouteInstanceID, "route_generation", current.RouteGeneration,
			"accepted_config_revision", selected.ConfigurationRevision, "current_config_revision", snapshot.Revision)
	}
	return nil
}

func workRouteModelMismatch(cause string) error {
	return configError(seam.CodeConfigInvalid, cause, "The requested work route and model do not match the exact saved provider configuration.")
}
