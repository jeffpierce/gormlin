package modeldiscovery

import (
	"context"
	"errors"
)

// ReadRoute preserves a matching successful observation during an actual live
// refresh, while keeping its original observation identity/time and the live
// refresh's separate status. It never promotes a failed or interrupted read.
func (a *Authority) ReadRoute(ctx context.Context, revision uint64, route RouteCoordinate) (RouteSnapshot, error) {
	out, err := a.readRoute(ctx, revision, route)
	if a == nil || a.log == nil {
		return out, err
	}
	cause := "qualified"
	if err != nil {
		cause = "read_failed"
		var discoveryError *Error
		if errors.As(err, &discoveryError) {
			cause = discoveryError.Cause
		}
	} else if !out.Current {
		cause = "current_runtime_unavailable"
	} else if out.LastSuccess == nil {
		cause = "inventory_not_observed"
	} else if out.Stale {
		cause = "latest_inventory_stale"
	} else if out.LastSuccess.ConfigurationRevision < revision {
		cause = "inventory_carried_across_revision"
	} else if out.Refreshing {
		cause = "current_success_refresh_in_progress"
	}
	latestID, latestCause, successID := "", "", ""
	var credentialGeneration int64
	if out.LatestAttempt != nil {
		latestID, latestCause = string(out.LatestAttempt.ID), out.LatestAttempt.Cause
	}
	if out.LastSuccess != nil {
		successID, credentialGeneration = string(out.LastSuccess.ID), out.LastSuccess.CredentialGeneration
	}
	a.log.Debug("route model inventory qualified", "module", "modeldiscovery",
		"route_instance_id", route.RouteInstanceID, "route_generation", route.RouteGeneration,
		"configuration_revision", revision, "runtime_revision", out.ObservedConfigurationRevision,
		"current", out.Current, "refreshing", out.Refreshing, "stale", out.Stale,
		"latest_observation_id", latestID, "latest_cause", latestCause,
		"successful_observation_id", successID, "credential_generation", credentialGeneration,
		"cause", cause)
	return out, err
}
