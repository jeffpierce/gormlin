package modeldiscovery

import "context"

func (a *Authority) logCarriedObservation(ctx context.Context, route RouteCoordinate,
	observation *RouteObservation, readRevision, activeRevision uint64) {
	if a == nil || a.log == nil || observation == nil || observation.ConfigurationRevision >= readRevision {
		return
	}
	a.log.DebugContext(ctx, "route model inventory carried across revision", "module", "modeldiscovery",
		"operation_id", observation.ID, "decision", "reuse_retained_observation", "cause", "route_coordinate_and_credential_generation_match",
		"route_instance_id", route.RouteInstanceID, "route_generation", route.RouteGeneration,
		"observation_id", observation.ID, "credential_generation", observation.CredentialGeneration,
		"recorded_revision", observation.ConfigurationRevision, "read_revision", readRevision,
		"active_revision", activeRevision)
}
