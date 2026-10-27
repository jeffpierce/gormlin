package modeldiscovery

import (
	"context"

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
	m := &a.mem
	m.mu.Lock()
	latestScopes := m.routeMatches(route, revision, false, false)
	successScopes := m.routeMatches(route, revision, false, true)
	if len(latestScopes) == 0 || latestScopes[0].latest == nil {
		m.mu.Unlock()
		return out, nil
	}
	out.LatestAttempt = clone(latestScopes[0].latest)
	if len(successScopes) > 0 {
		out.LastSuccess = clone(successScopes[0].success)
	}
	m.mu.Unlock()
	if out.LastSuccess != nil {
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
