package modeldiscovery

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
)

// ReadRoute never contacts a provider. It verifies the exact route at the active
// runtime revision, then reads retained observations no newer than the request.
// A failed lease leaves historical evidence visible but stale.
func (a *Authority) readRoute(ctx context.Context, revision uint64, route RouteCoordinate) (RouteSnapshot, error) {
	out := RouteSnapshot{RequestedRoute: route, RequestedConfigurationRevision: revision, Stale: true}
	if ctx == nil {
		ctx = context.Background()
	}
	if a == nil || a.db == nil || a.runtime == nil {
		return out, &Error{Cause: "authority_unavailable"}
	}
	if revision == 0 || !validRoute(route) {
		return out, &Error{Cause: "invalid_route"}
	}
	diagnostic := a.runtime.Diagnostics()
	out.ObservedConfigurationRevision = diagnostic.ActiveRevision
	leaseRevision := revision
	if diagnostic.ActiveRevision > revision {
		leaseRevision = diagnostic.ActiveRevision
	}
	var credentialGeneration int64
	lease, err := a.runtime.AcquireRoute(ctx, leaseRevision,
		providerruntime.ResourceKey{RouteInstanceID: route.RouteInstanceID, Generation: route.RouteGeneration},
		route.AccountID, route.RouteTypeID, route.CredentialReference)
	if err == nil && lease != nil {
		credentialGeneration = lease.Snapshot().CredentialGeneration
		out.runtimeCredentialGeneration = credentialGeneration
		out.Current = credentialGeneration > 0
		_ = lease.Release(context.Background())
	} else if err != nil {
		a.log.Debug("route model inventory lease refused", "module", "modeldiscovery",
			"route_instance_id", route.RouteInstanceID, "route_generation", route.RouteGeneration,
			"configuration_revision", revision, "cause", classifyRoute(err))
	}
	a.mu.Lock()
	active, busy := a.flights[route.RouteInstanceID]
	a.mu.Unlock()
	out.Refreshing = busy && active.Route != nil && *active.Route == route && active.Revision == revision
	tx, err := a.db.BeginRead(ctx)
	if err != nil {
		return out, &Error{Cause: "read_failed"}
	}
	defer tx.Close()
	var latest, latestScopeKey, latestObservationScopeKey string
	var latestRevision int64
	err = tx.QueryRow(ctx, `SELECT scope.scope_key,scope.configuration_revision,attempt.scope_key,attempt.metadata_json
	 FROM route_model_discovery_scopes scope
	 JOIN route_model_discovery_observations attempt ON attempt.sequence=scope.latest_sequence
	 WHERE scope.route_id=? AND scope.account_id=? AND scope.route_type_id=?
	 AND scope.route_generation=? AND scope.credential_reference=? AND scope.configuration_revision<=?
	 ORDER BY attempt.sequence DESC LIMIT 1`,
		route.RouteInstanceID, route.AccountID, route.RouteTypeID, route.RouteGeneration,
		route.CredentialReference, revision).Scan(&latestScopeKey, &latestRevision, &latestObservationScopeKey, &latest)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, &Error{Cause: "read_failed"}
	}
	out.LatestAttempt, err = decodeRouteObservation(latest)
	if err != nil {
		return out, err
	}
	if !validStoredRouteScope(out.LatestAttempt, route, latestScopeKey, latestObservationScopeKey, latestRevision, revision) {
		return out, &Error{Cause: "stored_scope_invalid"}
	}
	var successScopeKey, successObservationScopeKey string
	var successRevision int64
	var success, models sql.NullString
	err = tx.QueryRow(ctx, `SELECT scope.scope_key,scope.configuration_revision,success.scope_key,success.metadata_json,scope.models_json
	 FROM route_model_discovery_scopes scope
	 JOIN route_model_discovery_observations success ON success.sequence=scope.success_sequence
	 WHERE scope.route_id=? AND scope.account_id=? AND scope.route_type_id=?
	 AND scope.route_generation=? AND scope.credential_reference=? AND scope.configuration_revision<=?
	 ORDER BY success.sequence DESC LIMIT 1`,
		route.RouteInstanceID, route.AccountID, route.RouteTypeID, route.RouteGeneration,
		route.CredentialReference, revision).Scan(&successScopeKey, &successRevision, &successObservationScopeKey, &success, &models)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, &Error{Cause: "read_failed"}
	}
	if success.Valid != models.Valid {
		return out, &Error{Cause: "stored_inventory_invalid"}
	}
	if success.Valid {
		out.LastSuccess, err = decodeRouteObservation(success.String)
		if err != nil {
			return out, err
		}
		if !validStoredRouteScope(out.LastSuccess, route, successScopeKey, successObservationScopeKey, successRevision, revision) {
			return out, &Error{Cause: "stored_scope_invalid"}
		}
		if err := attachRouteModels(out.LastSuccess, models.String); err != nil {
			return out, err
		}
		a.reresolveOpenAIEffort(out.LastSuccess)
		if out.LatestAttempt.ID == out.LastSuccess.ID {
			out.LatestAttempt.Models = out.LastSuccess.Models
		}
	}
	if out.LatestAttempt.FinishedAt == nil {
		out.LatestAttempt.Cause = "refresh_interrupted"
		if out.Refreshing && active.ID == out.LatestAttempt.ID {
			out.LatestAttempt.Cause = "refresh_in_progress"
		}
	}
	currentSuccess := out.Current && out.LastSuccess != nil && out.LastSuccess.CredentialGeneration == credentialGeneration
	if currentSuccess && out.LastSuccess.ConfigurationRevision < revision {
		a.logCarriedObservation(ctx, route, out.LastSuccess, revision, diagnostic.ActiveRevision)
	}
	latestSuccess := out.LatestAttempt.Outcome == Success && out.LatestAttempt.FinishedAt != nil &&
		out.LastSuccess != nil && out.LastSuccess.ID == out.LatestAttempt.ID
	modelAvailabilityObserved := out.LatestAttempt.ModelAvailability != nil && out.LatestAttempt.FinishedAt != nil &&
		out.LastSuccess != nil && out.LatestAttempt.CredentialGeneration == out.LastSuccess.CredentialGeneration
	refreshInProgress := out.Refreshing && active.ID == out.LatestAttempt.ID && out.LatestAttempt.FinishedAt == nil
	out.Stale = !currentSuccess || (!latestSuccess && !modelAvailabilityObserved && !refreshInProgress)
	return out, nil
}
