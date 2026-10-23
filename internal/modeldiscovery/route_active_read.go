package modeldiscovery

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadRouteAtActiveGeneration reads a route whose caller holds an older route
// generation, for example a conversation's model choice pinned before an
// unrelated settings edit advanced the generation. It moves the coordinate
// to the runtime's active generation for the same route instance only when
// that active resource carries the same credential generation. ReadRoute then
// still checks the account, route type and credential reference through the
// route lease, so a real provider change keeps reading as stale.
func (a *Authority) ReadRouteAtActiveGeneration(ctx context.Context, revision uint64, route RouteCoordinate,
	credentialGeneration int64) (RouteSnapshot, bool, error) {
	if a == nil || a.runtime == nil || credentialGeneration < 1 {
		return RouteSnapshot{}, false, nil
	}
	diagnostic := a.runtime.Diagnostics()
	for _, resource := range diagnostic.Resources {
		if resource.RouteInstanceID != string(route.RouteInstanceID) || !resource.Active ||
			resource.CredentialGeneration != credentialGeneration || resource.Generation == route.RouteGeneration {
			continue
		}
		moved := route
		moved.RouteGeneration = resource.Generation
		if diagnostic.ActiveRevision > revision {
			revision = diagnostic.ActiveRevision
		}
		a.log.Debug("route read moved to active generation", "module", string(seam.ModuleModelDiscovery),
			"route_instance_id", route.RouteInstanceID, "pinned_generation", route.RouteGeneration,
			"active_generation", resource.Generation, "credential_generation", credentialGeneration,
			"configuration_revision", revision)
		snapshot, err := a.ReadRoute(ctx, revision, moved)
		return snapshot, true, err
	}
	return RouteSnapshot{}, false, nil
}
