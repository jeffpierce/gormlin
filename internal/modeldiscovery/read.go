package modeldiscovery

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Read only consults value-only runtime diagnostics and the local ledger. It
// does not acquire leases, resolve credentials, repair state, or refresh models.
func (a *Authority) Read(ctx context.Context, exactBinding seam.BindingCoordinate) (Snapshot, error) {
	out := Snapshot{RequestedBinding: exactBinding, Stale: true}
	if ctx == nil {
		ctx = context.Background()
	}
	if a == nil || a.db == nil || a.runtime == nil {
		return out, &Error{Cause: "authority_unavailable"}
	}
	if !validBinding(exactBinding) {
		return out, &Error{Cause: "invalid_binding"}
	}
	diagnostic := a.runtime.Diagnostics()
	out.ObservedConfigurationRevision = diagnostic.ActiveRevision
	key := ""
	for _, b := range diagnostic.Bindings {
		if b.Binding != exactBinding {
			continue
		}
		o := Observation{Binding: b.Binding}
		setCredential(&o, b)
		key = scopeKey(o)
		out.Current = !diagnostic.Held && !diagnostic.Closed
		break
	}
	a.mu.Lock()
	activeFlight, busy := a.flights[exactBinding.RouteInstanceID]
	a.mu.Unlock()
	out.Refreshing = busy && activeFlight.Binding.AccountID == exactBinding.AccountID &&
		activeFlight.Binding.RouteTypeID == exactBinding.RouteTypeID && activeFlight.Binding.RouteGeneration == exactBinding.RouteGeneration
	tx, err := a.db.BeginRead(ctx)
	if err != nil {
		return out, &Error{Cause: "read_failed"}
	}
	defer tx.Close()
	if key == "" {
		// A historical coordinate has no active credential to resolve. Choose its
		// most recently observed credential scope, never any newer route generation.
		err = tx.QueryRow(ctx, `SELECT scope_key FROM model_discovery_scopes
		 WHERE route_id=? AND account_id=? AND route_type_id=? AND route_generation=?
		 ORDER BY latest_sequence DESC LIMIT 1`, exactBinding.RouteInstanceID, exactBinding.AccountID,
			exactBinding.RouteTypeID, exactBinding.RouteGeneration).Scan(&key)
		if errors.Is(err, sql.ErrNoRows) {
			return out, nil
		}
		if err != nil {
			return out, &Error{Cause: "read_failed"}
		}
	}
	var latest string
	var success, models sql.NullString
	err = tx.QueryRow(ctx, `SELECT attempt.metadata_json,success.metadata_json,scope.models_json
	 FROM model_discovery_scopes scope
	 JOIN model_discovery_observations attempt ON attempt.sequence=scope.latest_sequence
	 LEFT JOIN model_discovery_observations success ON success.sequence=scope.success_sequence
	 WHERE scope.scope_key=?`, key).Scan(&latest, &success, &models)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, &Error{Cause: "read_failed"}
	}
	out.LatestAttempt, err = decodeObservation(latest)
	if err != nil {
		return out, err
	}
	if scopeKey(*out.LatestAttempt) != key {
		return out, &Error{Cause: "stored_scope_invalid"}
	}
	if success.Valid != models.Valid {
		return out, &Error{Cause: "stored_inventory_invalid"}
	}
	if success.Valid {
		out.LastSuccess, err = decodeObservation(success.String)
		if err != nil {
			return out, err
		}
		if scopeKey(*out.LastSuccess) != key {
			return out, &Error{Cause: "stored_scope_invalid"}
		}
		if err := attachModels(out.LastSuccess, models.String); err != nil {
			return out, err
		}
		a.reresolveOpenAIBindingEffort(out.LastSuccess)
		if out.LatestAttempt.ID == out.LastSuccess.ID {
			out.LatestAttempt.Models = out.LastSuccess.Models
		}
	}
	if out.LatestAttempt.FinishedAt == nil {
		out.LatestAttempt.Cause = "refresh_interrupted"
		if out.Refreshing && activeFlight.ID == out.LatestAttempt.ID {
			out.LatestAttempt.Cause = "refresh_in_progress"
		}
	}
	out.Stale = !out.Current || out.LatestAttempt.Outcome != Success ||
		out.LatestAttempt.FinishedAt == nil || out.LastSuccess == nil || out.LastSuccess.ID != out.LatestAttempt.ID
	return out, nil
}
