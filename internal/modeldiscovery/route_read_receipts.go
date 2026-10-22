package modeldiscovery

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type carryReceipt struct {
	ObservationID seam.OpaqueID
	ReadRevision  uint64
}

func (a *Authority) logCarriedObservation(ctx context.Context, route RouteCoordinate,
	observation *RouteObservation, readRevision, activeRevision uint64) {
	if a == nil || a.log == nil || observation == nil || observation.ConfigurationRevision >= readRevision {
		return
	}
	a.mu.Lock()
	if a.carried == nil {
		a.carried = make(map[seam.OpaqueID]carryReceipt)
	}
	previous, exists := a.carried[route.RouteInstanceID]
	if exists && previous.ObservationID == observation.ID && previous.ReadRevision == readRevision {
		a.mu.Unlock()
		return
	}
	a.carried[route.RouteInstanceID] = carryReceipt{ObservationID: observation.ID, ReadRevision: readRevision}
	a.mu.Unlock()
	a.log.InfoContext(ctx, "route model inventory carried across revision", "module", "modeldiscovery",
		"operation_id", observation.ID, "decision", "reuse_retained_observation", "cause", "route_coordinate_and_credential_generation_match",
		"route_instance_id", route.RouteInstanceID, "route_generation", route.RouteGeneration,
		"observation_id", observation.ID, "credential_generation", observation.CredentialGeneration,
		"recorded_revision", observation.ConfigurationRevision, "read_revision", readRevision,
		"active_revision", activeRevision)
}
