package provideractivation

import "github.com/jeffpierce/gormlin/internal/providerconfig"

func enabledBindingCount(bindings []providerconfig.Binding, routeID string) int {
	count := 0
	for _, binding := range bindings {
		if binding.RouteID == routeID && binding.Enabled {
			count++
		}
	}
	return count
}

func countEnabledUnboundRoutes(desired providerconfig.Desired) int {
	count := 0
	for _, route := range desired.Routes {
		if route.Enabled && route.BillingLaneID != "" && enabledBindingCount(desired.Bindings, route.ID) == 0 {
			count++
		}
	}
	return count
}
