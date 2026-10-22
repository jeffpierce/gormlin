package codex

import (
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// NewManagedRouteDiscoverer admits model/list through an exact native route.
// It carries no model binding ID or vendor model ID and exposes no dispatch.
func NewManagedRouteDiscoverer(accountID, routeID seam.OpaqueID, generation int,
	home *managedhome.Home, broker *managedbroker.Coordinator,
	admission managedprocess.Admission) (seam.ProviderModelDiscoverer, error) {
	if accountID == "" || routeID == "" || generation < 1 || home == nil || broker == nil ||
		home.Affinity().Validate() != nil || home.Affinity().AccountID != accountID ||
		admission.AccountID != accountID || !managedCredentialMatches(admission.Binding, home.Affinity()) {
		return nil, managedFailure("managed_route_discovery_invalid")
	}
	return &ManagedAdapter{
		binding: seam.BindingCoordinate{AccountID: accountID, RouteInstanceID: routeID,
			RouteTypeID: managedRouteTypeID, RouteGeneration: generation, ExecutionMode: seam.ExecutionModeNativeAgent},
		home: home, affinity: home.Affinity(), broker: broker,
		admission: managedprocess.Admission{AccountID: accountID, Binding: clonePreparedBinding(admission.Binding)},
	}, nil
}
