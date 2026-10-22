package modeldiscovery

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func routeMetadata(o RouteObservation) ([]byte, error) {
	o.Models = nil
	encoded, err := json.Marshal(o)
	if err != nil || len(encoded) > 32768 {
		return nil, &Error{Cause: "observation_invalid"}
	}
	return encoded, nil
}

func (a *Authority) startRoute(ctx context.Context, o RouteObservation) (int64, error) {
	encoded, err := routeMetadata(o)
	if err != nil {
		return 0, err
	}
	tx, err := a.db.BeginWrite(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	key := routeScopeKey(o.Route, o.ConfigurationRevision)
	result, err := tx.Exec(ctx, `INSERT INTO route_model_discovery_observations
	 (observation_id,scope_key,metadata_json) VALUES(?,?,?)`, o.ID, key, string(encoded))
	if err != nil {
		return 0, err
	}
	sequence, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO route_model_discovery_scopes
	 (scope_key,route_id,account_id,route_type_id,route_generation,configuration_revision,
	 credential_reference,latest_sequence) VALUES(?,?,?,?,?,?,?,?)
	 ON CONFLICT(scope_key) DO UPDATE SET latest_sequence=excluded.latest_sequence
	 WHERE route_model_discovery_scopes.latest_sequence < excluded.latest_sequence`,
		key, o.Route.RouteInstanceID, o.Route.AccountID, o.Route.RouteTypeID,
		o.Route.RouteGeneration, o.ConfigurationRevision, o.Route.CredentialReference, sequence)
	if err != nil {
		return 0, err
	}
	return sequence, tx.Commit()
}

func (a *Authority) finishRoute(ctx context.Context, sequence int64, o RouteObservation, models []byte) error {
	encoded, err := routeMetadata(o)
	if err != nil {
		return err
	}
	tx, err := a.db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	key := routeScopeKey(o.Route, o.ConfigurationRevision)
	result, err := tx.Exec(ctx, `UPDATE route_model_discovery_observations SET metadata_json=?
	 WHERE sequence=? AND observation_id=? AND scope_key=?`, string(encoded), sequence, o.ID, key)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return &Error{Cause: "observation_missing"}
	}
	if o.Outcome == Success {
		_, err = tx.Exec(ctx, `UPDATE route_model_discovery_scopes SET success_sequence=?,models_json=?
		 WHERE scope_key=? AND latest_sequence=? AND (success_sequence IS NULL OR success_sequence<=?)`,
			sequence, string(models), key, sequence, sequence)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func decodeRouteObservation(data string) (*RouteObservation, error) {
	if len(data) > 32768 {
		return nil, &Error{Cause: "stored_observation_invalid"}
	}
	var o RouteObservation
	if json.Unmarshal([]byte(data), &o) != nil || !boundedText(string(o.ID), 256, true) ||
		o.StartedAt.IsZero() || o.ConfigurationRevision == 0 || !validRoute(o.Route) ||
		o.CredentialGeneration < 0 || o.ModelCount < 0 || o.ModelCount > seam.ProviderModelLimit ||
		!boundedText(o.Cause, 256, true) || !boundedText(o.ProviderRequestID, 512, false) || o.Models != nil ||
		(o.Outcome != Success && o.Outcome != Failed && o.Outcome != Unavailable) ||
		(o.Outcome == Success && (o.FinishedAt == nil || o.CredentialGeneration == 0)) ||
		(o.ModelAvailability != nil && !validModelAvailabilityObservation(&o)) ||
		(o.ModelAvailability == nil && o.Cause == "model_availability_observed") {
		return nil, &Error{Cause: "stored_observation_invalid"}
	}
	return &o, nil
}

func attachRouteModels(o *RouteObservation, data string) error {
	if o == nil || o.Outcome != Success || len(data) > MaxPayloadBytes {
		return &Error{Cause: "stored_inventory_invalid"}
	}
	var models []seam.ProviderModel
	if json.Unmarshal([]byte(data), &models) != nil || len(models) != o.ModelCount {
		return &Error{Cause: "stored_inventory_invalid"}
	}
	normalized, err := validateModels(seam.ProviderModelList{Models: models, ProviderRequestID: o.ProviderRequestID})
	if err != nil {
		return &Error{Cause: "stored_inventory_invalid"}
	}
	if err := json.Unmarshal(normalized, &models); err != nil {
		return &Error{Cause: "stored_inventory_invalid"}
	}
	if models == nil {
		models = []seam.ProviderModel{}
	}
	o.Models = models
	return nil
}
