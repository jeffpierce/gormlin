package providerconfig

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var ErrRoutePolicyUnresolved = errors.New("provider route payer or mode policy is unresolved")

// EffectiveRoutePolicy reads explicit route policy or derives legacy policy
// only when every enabled binding agrees. It never treats slice order as authority.
func EffectiveRoutePolicy(route Route, bindings []Binding) (string, []seam.ExecutionMode, error) {
	if route.BillingLaneID != "" || len(route.Modes) != 0 {
		if route.BillingLaneID == "" || len(route.Modes) == 0 {
			return "", nil, ErrRoutePolicyUnresolved
		}
		modes := append([]seam.ExecutionMode(nil), route.Modes...)
		return route.BillingLaneID, modes, nil
	}
	lane := ""
	var mode seam.ExecutionMode
	count := 0
	for _, binding := range bindings {
		if binding.RouteID != route.ID || !binding.Enabled {
			continue
		}
		if count == 0 {
			lane, mode = binding.BillingLaneID, binding.Mode
		} else if lane != binding.BillingLaneID || mode != binding.Mode {
			return "", nil, ErrRoutePolicyUnresolved
		}
		count++
	}
	if count == 0 || lane == "" || !mode.Valid() {
		return "", nil, ErrRoutePolicyUnresolved
	}
	return lane, []seam.ExecutionMode{mode}, nil
}

func RouteAllowsMode(route Route, mode seam.ExecutionMode, bindings []Binding) bool {
	_, modes, err := EffectiveRoutePolicy(route, bindings)
	if err != nil {
		return false
	}
	for _, allowed := range modes {
		if allowed == mode {
			return true
		}
	}
	return false
}

func routeModeContains(modes []seam.ExecutionMode, mode seam.ExecutionMode) bool {
	for _, candidate := range modes {
		if candidate == mode {
			return true
		}
	}
	return false
}
