package modeldiscovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecordModelUnavailable retains a Gemini send refusal in the route inventory.
func (a *Authority) RecordModelUnavailable(ctx context.Context, operationID seam.OpaqueID,
	coordinate seam.RouteModelCoordinate, status int, cause string) error {
	return a.recordModelAvailability(ctx, operationID, coordinate, "unavailable", status, cause, false)
}

// RecordModelAccepted clears a prior mark only after a real completed send.
func (a *Authority) RecordModelAccepted(ctx context.Context, operationID seam.OpaqueID,
	coordinate seam.RouteModelCoordinate) error {
	return a.recordModelAvailability(ctx, operationID, coordinate, "accepted", 200, "send_completed", true)
}

func (a *Authority) recordModelAvailability(ctx context.Context, operationID seam.OpaqueID,
	coordinate seam.RouteModelCoordinate, state string, status int, cause string, requireUnavailable bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	route := RouteCoordinate{AccountID: coordinate.AccountID, RouteInstanceID: coordinate.RouteInstanceID,
		RouteTypeID: coordinate.RouteTypeID, RouteGeneration: coordinate.RouteGeneration,
		CredentialReference: coordinate.CredentialReference}
	valid := state == "unavailable" && status == 404 && cause == "model_retired" ||
		state == "accepted" && status == 200 && cause == "send_completed"
	if a == nil || a.db == nil || !valid || !validRoute(route) || operationID == "" ||
		coordinate.ConfigurationRevision == 0 || coordinate.CredentialGeneration < 1 ||
		!boundedText(coordinate.VendorModelID, 256, true) {
		return &Error{Cause: "invalid_model_availability_observation"}
	}
	started := time.Now().UTC()
	o := RouteObservation{ID: seam.NewOpaqueID(), StartedAt: started, ConfigurationRevision: coordinate.ConfigurationRevision,
		Route: route, CredentialGeneration: coordinate.CredentialGeneration, Outcome: Unavailable,
		Cause: "model_availability_observed", ModelAvailability: &ModelAvailabilityObservation{OperationID: operationID,
			ModelID: coordinate.VendorModelID, State: state, HTTPStatus: status, Cause: cause}}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), PersistenceTimeout)
	defer cancel()
	recorded, err := a.persistModelAvailability(persistCtx, &o, requireUnavailable)
	if err != nil {
		receiptCause := "persistence_failed"
		var discoveryErr *Error
		if errors.As(err, &discoveryErr) {
			receiptCause = discoveryErr.Cause
		}
		a.logModelAvailability(o, false, receiptCause, true)
		return &Error{Cause: receiptCause}
	}
	if recorded {
		a.logModelAvailability(o, o.ModelAvailability.Applied, cause, false)
	}
	return nil
}

func (a *Authority) persistModelAvailability(ctx context.Context, observation *RouteObservation, requireUnavailable bool) (bool, error) {
	observation.FinishedAt = ptrTime(time.Now().UTC())
	key := routeScopeKey(observation.Route, observation.ConfigurationRevision)
	tx, err := a.db.BeginWrite(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	mark := observation.ModelAvailability
	if requireUnavailable {
		state, err := latestModelAvailability(ctx, tx, key, observation.CredentialGeneration, mark.ModelID)
		if err != nil {
			return false, err
		}
		if state != "unavailable" {
			return false, nil
		}
	}
	var successSequence sql.NullInt64
	var successMetadata, storedModels sql.NullString
	err = tx.QueryRow(ctx, `SELECT scope.success_sequence,success.metadata_json,scope.models_json
		FROM route_model_discovery_scopes scope
		LEFT JOIN route_model_discovery_observations success ON success.sequence=scope.success_sequence
		WHERE scope.scope_key=?`, key).Scan(&successSequence, &successMetadata, &storedModels)
	hasScope := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if successSequence.Valid != successMetadata.Valid || successMetadata.Valid != storedModels.Valid {
		return false, &Error{Cause: "stored_inventory_invalid"}
	}
	var inventory []byte
	if successMetadata.Valid {
		inventory, observation.ModelAvailability.Applied, err = applyModelAvailability(successMetadata.String, storedModels.String, observation)
		if err != nil {
			return false, err
		}
	}
	if inventory != nil {
		var models []seam.ProviderModel
		if json.Unmarshal(inventory, &models) != nil {
			return false, &Error{Cause: "stored_inventory_invalid"}
		}
		observation.ModelCount = len(models)
	}
	metadata, err := routeMetadata(*observation)
	if err != nil {
		return false, err
	}
	result, err := tx.Exec(ctx, `INSERT INTO route_model_discovery_observations
		(observation_id,scope_key,metadata_json) VALUES(?,?,?)`, observation.ID, key, string(metadata))
	if err != nil {
		return false, err
	}
	sequence, err := result.LastInsertId()
	if err != nil {
		return false, err
	}
	if !hasScope {
		_, err = tx.Exec(ctx, `INSERT INTO route_model_discovery_scopes
			(scope_key,route_id,account_id,route_type_id,route_generation,configuration_revision,
			credential_reference,latest_sequence) VALUES(?,?,?,?,?,?,?,?)`, key, observation.Route.RouteInstanceID,
			observation.Route.AccountID, observation.Route.RouteTypeID, observation.Route.RouteGeneration,
			observation.ConfigurationRevision, observation.Route.CredentialReference, sequence)
	} else if inventory != nil {
		var result sql.Result
		result, err = tx.Exec(ctx, `UPDATE route_model_discovery_scopes SET latest_sequence=?,models_json=?
			WHERE scope_key=? AND success_sequence=?`, sequence, string(inventory), key, successSequence.Int64)
		if err == nil {
			var count int64
			count, err = result.RowsAffected()
			if err == nil && count != 1 {
				err = &Error{Cause: "inventory_changed"}
			}
		}
	} else {
		_, err = tx.Exec(ctx, `UPDATE route_model_discovery_scopes SET latest_sequence=? WHERE scope_key=?`, sequence, key)
	}
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func latestModelAvailability(ctx context.Context, tx *ledger.WriteTx, key string, generation int64, modelID string) (string, error) {
	rows, err := tx.Query(ctx, `SELECT metadata_json FROM route_model_discovery_observations WHERE scope_key=? ORDER BY sequence DESC`, key)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var metadata string
		if err := rows.Scan(&metadata); err != nil {
			return "", err
		}
		observation, err := decodeRouteObservation(metadata)
		if err != nil {
			return "", err
		}
		if observation.ModelAvailability != nil && observation.CredentialGeneration == generation &&
			observation.ModelAvailability.ModelID == modelID {
			return observation.ModelAvailability.State, nil
		}
	}
	return "", rows.Err()
}

func applyModelAvailability(metadata, stored string, event *RouteObservation) ([]byte, bool, error) {
	success, err := decodeRouteObservation(metadata)
	if err != nil {
		return nil, false, err
	}
	if success.Outcome != Success || success.Route != event.Route ||
		success.ConfigurationRevision != event.ConfigurationRevision || success.CredentialGeneration != event.CredentialGeneration {
		return nil, false, nil
	}
	if err := attachRouteModels(success, stored); err != nil {
		return nil, false, err
	}
	changed := false
	found := false
	for index := range success.Models {
		model := &success.Models[index]
		if model.ID != event.ModelAvailability.ModelID {
			continue
		}
		found = true
		if event.ModelAvailability.State == "unavailable" {
			model.UnavailableReason = seam.ProviderModelUnavailableGeminiRetired
			changed = true
		} else if model.UnavailableReason == seam.ProviderModelUnavailableGeminiRetired {
			model.UnavailableReason = ""
			changed = true
		}
		break
	}
	if !found && event.ModelAvailability.State == "unavailable" {
		if len(success.Models) >= seam.ProviderModelLimit {
			return nil, false, &Error{Cause: "inventory_limit"}
		}
		success.Models = append(success.Models, seam.ProviderModel{ID: event.ModelAvailability.ModelID,
			DisplayName: event.ModelAvailability.ModelID, UnavailableReason: seam.ProviderModelUnavailableGeminiRetired})
		changed = true
	}
	if !changed {
		return nil, false, nil
	}
	encoded, err := validateModels(seam.ProviderModelList{Models: success.Models, ProviderRequestID: success.ProviderRequestID})
	return encoded, true, err
}

func (a *Authority) logModelAvailability(observation RouteObservation, applied bool, cause string, warning bool) {
	if a == nil || a.log == nil || observation.ModelAvailability == nil {
		return
	}
	mark := observation.ModelAvailability
	decision := "mark_model_unavailable"
	if mark.State == "accepted" {
		decision = "clear_model_unavailable"
	}
	attrs := []any{"module", string(seam.ModuleModelDiscovery), "operation_id", mark.OperationID,
		"decision", decision, "cause", cause, "provider_cause", mark.Cause, "state", mark.State,
		"account_id", observation.Route.AccountID, "route_instance_id", observation.Route.RouteInstanceID,
		"route_type_id", observation.Route.RouteTypeID, "route_generation", observation.Route.RouteGeneration,
		"credential_reference_id", observation.Route.CredentialReference,
		"configuration_revision", observation.ConfigurationRevision, "credential_generation", observation.CredentialGeneration,
		"model_id", mark.ModelID, "http_status", mark.HTTPStatus, "observation_id", observation.ID, "applied", applied}
	if warning {
		a.log.Warn("route model availability observation", attrs...)
		return
	}
	a.log.Log(context.Background(), slog.LevelInfo, "route model availability observation", attrs...)
}

func validModelAvailabilityObservation(observation *RouteObservation) bool {
	if observation == nil || observation.ModelAvailability == nil {
		return false
	}
	mark := observation.ModelAvailability
	validState := mark.State == "unavailable" && mark.HTTPStatus == 404 && mark.Cause == "model_retired" ||
		mark.State == "accepted" && mark.HTTPStatus == 200 && mark.Cause == "send_completed"
	return observation.Outcome == Unavailable && observation.FinishedAt != nil &&
		observation.Cause == "model_availability_observed" && observation.CredentialGeneration > 0 &&
		boundedText(string(mark.OperationID), 256, true) && boundedText(mark.ModelID, 256, true) && validState
}

func ptrTime(value time.Time) *time.Time { return &value }
