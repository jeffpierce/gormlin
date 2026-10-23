package provideractivation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providergeneration"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// requireLiveReuse keeps generation reuse safe. A route may only keep its prior
// generation when the runtime still holds an active resource for that exact
// key. Reuse then carries the resource into the next revision. A route that
// was retired, or published unavailable, would otherwise hit the runtime's
// retired-key fence and never come back. Those routes are reserved a fresh
// generation, which is the old behavior, with cause prior_resource_unavailable.
func (a *Authority) requireLiveReuse(ctx context.Context, priorRevision uint64, desired providerconfig.Desired,
	decision *providerGenerationDecision) {
	for _, route := range activeProviderRoutes(desired) {
		if decision.reservedIDs[route.ID] {
			continue
		}
		key := providerruntime.ResourceKey{RouteInstanceID: seam.OpaqueID(route.ID), Generation: decision.generations[route.ID]}
		lease, err := a.runtime.AcquireActiveRoute(ctx, priorRevision, key, seam.OpaqueID(route.AccountID),
			seam.OpaqueID(route.TypeID), seam.CredentialReferenceID(route.CredentialID))
		if err == nil && lease != nil {
			_ = lease.Release(ctx)
			continue
		}
		decision.reserve = append(decision.reserve, providergeneration.RouteIdentity{
			RouteInstanceID: route.ID, AccountID: route.AccountID, RouteTypeID: route.TypeID,
		})
		decision.causes[route.ID] = "prior_resource_unavailable"
		decision.reservedIDs[route.ID] = true
		if decision.reused > 0 {
			decision.reused--
		}
	}
}
