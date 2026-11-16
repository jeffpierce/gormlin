package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// projectCompatLaneClasses shows the billing lane of an OpenAI-compatible
// route with the class its requests carry (providerconfig.CompatRequestClass,
// from the route's saved settings and its last listing), so Admin, the ceiling
// targets read from this topology and the usage strip name a host on this
// computer that states no price as local. The saved lane is not changed. A
// lane any other route also pays from keeps its saved class.
func (r *AdminReader) projectCompatLaneClasses(ctx context.Context, revision uint64, desired providerconfig.Desired, out *seam.ProviderTopology) {
	payers := map[string]int{}
	for _, route := range desired.Routes {
		if route.Enabled {
			payers[route.BillingLaneID]++
		}
	}
	decided := map[string]string{}
	for _, route := range desired.Routes {
		if !route.Enabled || route.TypeID != providerconfig.RouteTypeOpenAICompatHTTP || payers[route.BillingLaneID] != 1 {
			continue
		}
		settings, err := providerconfig.DecodeCompatSettings(route.Settings)
		if err != nil {
			continue
		}
		for _, lane := range out.BillingLanes {
			if lane.ID != route.BillingLaneID {
				continue
			}
			models, read := r.compatListing(ctx, revision, route, out.Routes)
			d := providerconfig.CompatRequestClass(lane.IntendedClass, settings, providerconfig.CompatAccountListing(settings, models, read))
			decided[lane.ID] = d.Class
			if r.log != nil {
				r.log.Debug("provider topology lane request class", append([]any{"module", "providerhost", "account_id", route.AccountID,
					"route_instance_id", route.ID, "billing_lane_id", lane.ID, "saved_class", lane.IntendedClass}, d.LogAttrs()...)...)
			}
		}
	}
	for i := range out.BillingLanes {
		if class, ok := decided[out.BillingLanes[i].ID]; ok {
			out.BillingLanes[i].IntendedClass = class
		}
	}
}

// compatListing is the last model listing read for the route's current
// generation in this process, and whether one was.
func (r *AdminReader) compatListing(ctx context.Context, revision uint64, route providerconfig.Route, routes []seam.ProviderTopologyRoute) ([]seam.ProviderModel, bool) {
	if r.resources == nil || r.resources.ModelDiscovery == nil {
		return nil, false
	}
	generation := 0
	for _, item := range routes {
		if item.ID == route.ID {
			generation = item.Generation
		}
	}
	if generation <= 0 {
		return nil, false
	}
	observed, err := r.resources.ModelDiscovery.ReadRoute(ctx, revision, modeldiscovery.RouteCoordinate{AccountID: seam.OpaqueID(route.AccountID),
		RouteInstanceID: seam.OpaqueID(route.ID), RouteTypeID: seam.OpaqueID(route.TypeID), RouteGeneration: generation,
		CredentialReference: seam.CredentialReferenceID(route.CredentialID)})
	if err != nil || observed.LastSuccess == nil {
		return nil, false
	}
	return observed.LastSuccess.Models, true
}
