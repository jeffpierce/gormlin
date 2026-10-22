package provideractivation

import (
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
)

// Only this value copy changes enablement. Durable desired intent, credential
// uses, payer identity, settings and route generations remain authoritative.
func runtimeProviderExpectation(d providerconfig.Desired, excluded map[string]providerruntime.RouteUnavailable) providerconfig.Desired {
	out := d.DeepCopy()
	active := map[string]bool{}
	for _, route := range activeProviderRoutes(d) {
		active[route.ID] = true
	}
	for i, route := range out.Routes {
		_, failed := excluded[route.ID]
		if failed || !active[route.ID] {
			out.Routes[i].Enabled = false
		}
	}
	for i, binding := range out.Bindings {
		_, failed := excluded[binding.RouteID]
		if failed || !active[binding.RouteID] {
			out.Bindings[i].Enabled = false
		}
	}
	return out
}
