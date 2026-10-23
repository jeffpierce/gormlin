package modeldiscovery

import (
	"context"
	"database/sql"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// RouteEvidence is the latest listing evidence for the current route identity
// and credential generation. Its observations retain the route generations
// where they were recorded.
type RouteEvidence struct {
	Current       bool
	Refreshing    bool
	LatestAttempt *RouteObservation
	LastSuccess   *RouteObservation
}

// ReadLatestRouteEvidence reads retained evidence across route generations.
// The supplied route generation must still be active, and its credential
// generation must match exactly before older evidence can be reused.
func (a *Authority) ReadLatestRouteEvidence(ctx context.Context, revision uint64, route RouteCoordinate,
	credentialGeneration int64) (RouteEvidence, error) {
	var out RouteEvidence
	if ctx == nil {
		ctx = context.Background()
	}
	if a == nil || a.db == nil || a.runtime == nil {
		return out, &Error{Cause: "authority_unavailable"}
	}
	if revision == 0 || !validRoute(route) || credentialGeneration < 1 {
		return out, &Error{Cause: "invalid_route"}
	}
	current, err := a.readRoute(ctx, revision, route)
	if err != nil {
		return out, err
	}
	if !current.Current || current.runtimeCredentialGeneration != credentialGeneration {
		return out, nil
	}
	out.Current = true
	tx, err := a.db.BeginRead(ctx)
	if err != nil {
		return out, &Error{Cause: "read_failed"}
	}
	defer tx.Close()
	out.LatestAttempt, err = latestRouteAttemptForCredential(ctx, tx, revision, route, credentialGeneration)
	if err != nil {
		return RouteEvidence{}, err
	}
	out.LastSuccess, err = a.latestRouteSuccessForCredential(ctx, tx, revision, route, credentialGeneration)
	if err != nil {
		return RouteEvidence{}, err
	}
	a.mu.Lock()
	active, busy := a.flights[route.RouteInstanceID]
	out.Refreshing = busy && out.LatestAttempt != nil && active.ID == out.LatestAttempt.ID
	a.mu.Unlock()
	return out, nil
}

func latestRouteAttemptForCredential(ctx context.Context, tx *ledger.ReadTx, revision uint64,
	route RouteCoordinate, credentialGeneration int64) (*RouteObservation, error) {
	rows, err := tx.Query(ctx, `SELECT scope.scope_key,scope.configuration_revision,attempt.scope_key,
		attempt.metadata_json FROM route_model_discovery_scopes scope
		JOIN route_model_discovery_observations attempt ON attempt.sequence=scope.latest_sequence
		WHERE scope.route_id=? AND scope.account_id=? AND scope.route_type_id=?
		AND scope.credential_reference=? AND scope.configuration_revision<=?
		ORDER BY attempt.sequence DESC`, route.RouteInstanceID, route.AccountID, route.RouteTypeID,
		route.CredentialReference, revision)
	if err != nil {
		return nil, &Error{Cause: "read_failed"}
	}
	defer rows.Close()
	for rows.Next() {
		var scopeKey, observationScopeKey, raw string
		var scopeRevision int64
		if err := rows.Scan(&scopeKey, &scopeRevision, &observationScopeKey, &raw); err != nil {
			return nil, &Error{Cause: "read_failed"}
		}
		observation, err := decodeRouteObservation(raw)
		if err != nil || !validStoredRouteEvidenceScope(observation, route, scopeKey, observationScopeKey, scopeRevision, revision) {
			return nil, &Error{Cause: "stored_scope_invalid"}
		}
		if observation.CredentialGeneration == credentialGeneration {
			return observation, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, &Error{Cause: "read_failed"}
	}
	return nil, nil
}

func (a *Authority) latestRouteSuccessForCredential(ctx context.Context, tx *ledger.ReadTx, revision uint64,
	route RouteCoordinate, credentialGeneration int64) (*RouteObservation, error) {
	rows, err := tx.Query(ctx, `SELECT scope.scope_key,scope.configuration_revision,success.scope_key,
		success.metadata_json,scope.models_json FROM route_model_discovery_scopes scope
		JOIN route_model_discovery_observations success ON success.sequence=scope.success_sequence
		WHERE scope.route_id=? AND scope.account_id=? AND scope.route_type_id=?
		AND scope.credential_reference=? AND scope.configuration_revision<=?
		ORDER BY success.sequence DESC`, route.RouteInstanceID, route.AccountID, route.RouteTypeID,
		route.CredentialReference, revision)
	if err != nil {
		return nil, &Error{Cause: "read_failed"}
	}
	defer rows.Close()
	for rows.Next() {
		var scopeKey, observationScopeKey, raw string
		var models sql.NullString
		var scopeRevision int64
		if err := rows.Scan(&scopeKey, &scopeRevision, &observationScopeKey, &raw, &models); err != nil {
			return nil, &Error{Cause: "read_failed"}
		}
		observation, err := decodeRouteObservation(raw)
		if err != nil || !validStoredRouteEvidenceScope(observation, route, scopeKey, observationScopeKey, scopeRevision, revision) {
			return nil, &Error{Cause: "stored_scope_invalid"}
		}
		if observation.CredentialGeneration != credentialGeneration {
			continue
		}
		if !models.Valid || attachRouteModels(observation, models.String) != nil {
			return nil, &Error{Cause: "stored_inventory_invalid"}
		}
		a.reresolveOpenAIEffort(observation)
		return observation, nil
	}
	if err := rows.Err(); err != nil {
		return nil, &Error{Cause: "read_failed"}
	}
	return nil, nil
}

func validStoredRouteEvidenceScope(observation *RouteObservation, route RouteCoordinate,
	scopeKey, observationScopeKey string, scopeRevision int64, readRevision uint64) bool {
	if observation == nil || scopeRevision < 1 || uint64(scopeRevision) > readRevision ||
		observation.ConfigurationRevision != uint64(scopeRevision) || observation.Route.RouteGeneration < 1 ||
		observation.Route.AccountID != route.AccountID || observation.Route.RouteInstanceID != route.RouteInstanceID ||
		observation.Route.RouteTypeID != route.RouteTypeID || observation.Route.CredentialReference != route.CredentialReference {
		return false
	}
	return routeScopeKey(observation.Route, observation.ConfigurationRevision) == scopeKey && observationScopeKey == scopeKey
}
