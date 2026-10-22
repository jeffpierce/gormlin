package modeldiscovery

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func metadata(o Observation) ([]byte, error) {
	o.Models = nil // History retains provenance, not repeated inventory payloads.
	return json.Marshal(o)
}

func (a *Authority) start(ctx context.Context, o Observation) (int64, error) {
	encoded, err := metadata(o)
	if err != nil {
		return 0, err
	}
	tx, err := a.db.BeginWrite(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	key := scopeKey(o)
	result, err := tx.Exec(ctx, `INSERT INTO model_discovery_observations(observation_id,scope_key,metadata_json) VALUES(?,?,?)`, o.ID, key, string(encoded))
	if err != nil {
		return 0, err
	}
	sequence, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO model_discovery_scopes
	 (scope_key,route_id,account_id,route_type_id,route_generation,credential_reference,credential_generation,latest_sequence)
	 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(scope_key) DO UPDATE SET latest_sequence=excluded.latest_sequence
	 WHERE model_discovery_scopes.latest_sequence < excluded.latest_sequence`, key,
		o.Binding.RouteInstanceID, o.Binding.AccountID, o.Binding.RouteTypeID, o.Binding.RouteGeneration,
		o.CredentialReference, o.CredentialGeneration, sequence)
	if err != nil {
		return 0, err
	}
	return sequence, tx.Commit()
}

func (a *Authority) finish(ctx context.Context, sequence int64, o Observation, models []byte) error {
	encoded, err := metadata(o)
	if err != nil {
		return err
	}
	tx, err := a.db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(ctx, `UPDATE model_discovery_observations SET metadata_json=? WHERE sequence=? AND observation_id=? AND scope_key=?`,
		string(encoded), sequence, o.ID, scopeKey(o))
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return &Error{Cause: "observation_missing"}
	}
	if o.Outcome == Success {
		// Sequence is allocated before contact. Even accidental multiple owners
		// cannot let an older flight replace a newer scope's accepted inventory.
		_, err = tx.Exec(ctx, `UPDATE model_discovery_scopes SET success_sequence=?,models_json=?
		 WHERE scope_key=? AND latest_sequence=? AND (success_sequence IS NULL OR success_sequence<=?)`,
			sequence, string(models), scopeKey(o), sequence, sequence)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// decodeObservation reads coordinator-authored metadata, then separately checks
// the untrusted inventory before returning it across the package boundary.
func decodeObservation(data string) (*Observation, error) {
	if len(data) > 32768 {
		return nil, &Error{Cause: "stored_observation_invalid"}
	}
	var o Observation
	if err := json.Unmarshal([]byte(data), &o); err != nil {
		return nil, &Error{Cause: "stored_observation_invalid"}
	}
	if o.ID == "" || !validBinding(o.Binding) || (o.Outcome != Success && o.Outcome != Failed && o.Outcome != Unavailable) {
		return nil, &Error{Cause: "stored_observation_invalid"}
	}
	return &o, nil
}

func attachModels(o *Observation, data string) error {
	if o == nil || o.Outcome != Success || len(data) > MaxPayloadBytes {
		return &Error{Cause: "stored_inventory_invalid"}
	}
	var models []seam.ProviderModel
	if err := json.Unmarshal([]byte(data), &models); err != nil {
		return &Error{Cause: "stored_inventory_invalid"}
	}
	if len(models) != o.ModelCount {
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
