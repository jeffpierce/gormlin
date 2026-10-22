package config

import (
	"context"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ValidateWorkRouteModel joins a retained work choice to the saved provider
// graph on the caller's writer. A retained coordinate is historical provenance;
// a future dispatch resolves its stable selection against current runtime state.
func (a *Authority) ValidateWorkRouteModel(ctx context.Context, tx *ledger.WriteTx, revision uint64, choice seam.RouteModelCoordinate) error {
	if a == nil || a.ledger == nil || tx == nil || !tx.BelongsTo(a.ledger) ||
		!choice.ProvenanceValid() {
		return workRouteModelMismatch("work_route_model_shape")
	}
	snapshot, err := currentWorkRouteModelSnapshot(ctx, tx)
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

func (a *Authority) ValidateWorkRouteModelDispatch(ctx context.Context, tx *ledger.WriteTx, revision uint64, choice seam.RouteModelCoordinate, accepted seam.Accepted) error {
	if err := a.ValidateWorkRouteModel(ctx, tx, revision, choice); err != nil {
		return err
	}
	snapshot, err := currentWorkRouteModelSnapshot(ctx, tx)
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
	if accepted.State != seam.AcceptanceAccepted || accepted.ConfigRevision.String() != strconv.FormatUint(snapshot.Revision, 10) ||
		selected == nil || !selected.RouteModelIntent.Complete() || !selected.ProvenanceValid() ||
		!seam.SameRouteModelSelection(selected.RouteModelIntent, current) ||
		selected.ConfigurationRevision != snapshot.Revision || selected.RouteGeneration != current.RouteGeneration ||
		selected.CredentialReference != current.CredentialReference ||
		accepted.SelectedBinding != selected.BindingProjection() || accepted.ProviderSnapshot == nil ||
		accepted.ProviderSnapshot.Metadata != metadata ||
		accepted.ProviderSnapshot.CredentialReferenceID != selected.CredentialReference ||
		accepted.ProviderSnapshot.CredentialGeneration != selected.CredentialGeneration {
		return workRouteModelMismatch("work_route_model_dispatch")
	}
	return nil
}

func currentWorkRouteModelSnapshot(ctx context.Context, tx *ledger.WriteTx) (Snapshot, error) {
	var revision uint64
	if err := tx.QueryRow(ctx, `SELECT revision FROM configuration_active WHERE singleton=1`).Scan(&revision); err != nil {
		return Snapshot{}, err
	}
	return ReadRevisionTx(ctx, tx, revision)
}

func sameAcceptedRouteModelCoordinate(accepted *seam.RouteModelCoordinate, choice seam.RouteModelCoordinate) bool {
	if accepted == nil || !accepted.ProvenanceValid() || !choice.ProvenanceValid() {
		return false
	}
	acceptedIntent, choiceIntent := accepted.RouteModelIntent, choice.RouteModelIntent
	acceptedIntent.ObservationID, choiceIntent.ObservationID = "", ""
	return acceptedIntent == choiceIntent
}

func workRouteModelMismatch(cause string) error {
	return configError(seam.CodeConfigInvalid, cause, "The requested work route and model do not match the exact saved provider configuration.")
}
