package child

import (
	"fmt"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// checkSpawnEffort refuses an effort token the chosen child model says it does
// not support, naming the levels it does. An empty token keeps the agent and
// Admin default. A model that reports no effort levels cannot be checked here,
// so its token goes through unchanged, the same as a DAG task's effort.
func checkSpawnEffort(effort string, route *seam.RouteModelCoordinate) error {
	if effort == "" || route == nil || route.Capabilities == nil || route.Capabilities.Effort == nil {
		return nil
	}
	capability := route.Capabilities.Effort
	if capability.Supported != nil && !*capability.Supported {
		return fmt.Errorf("%s: spawn effort %q refused: model %s reports no effort control", seam.CodeConfigInvalid, effort, route.VendorModelID)
	}
	if len(capability.Levels) == 0 {
		return nil
	}
	if level, ok := capability.Levels[effort]; ok && (level.Supported == nil || *level.Supported) {
		return nil
	}
	supported := make([]string, 0, len(capability.Levels))
	for name, level := range capability.Levels {
		if level.Supported == nil || *level.Supported {
			supported = append(supported, name)
		}
	}
	sort.Strings(supported)
	return fmt.Errorf("%s: spawn effort %q is not supported by model %s; supported: %s", seam.CodeConfigInvalid, effort, route.VendorModelID, strings.Join(supported, ", "))
}
