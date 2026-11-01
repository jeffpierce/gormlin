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
