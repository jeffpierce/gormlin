package providerconfig

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEffectiveRoutePolicyDerivesOnlyUnanimousLegacyBindings(t *testing.T) {
	route := Route{ID: "route"}
	bindings := []Binding{
		{ID: "one", RouteID: "route", BillingLaneID: "payer", Mode: seam.ExecutionModeOrdinary, Enabled: true},
		{ID: "two", RouteID: "route", BillingLaneID: "payer", Mode: seam.ExecutionModeOrdinary, Enabled: true},
	}
	lane, modes, err := EffectiveRoutePolicy(route, bindings)
	if err != nil || lane != "payer" || len(modes) != 1 || modes[0] != seam.ExecutionModeOrdinary {
		t.Fatalf("unanimous legacy policy not derived: lane=%q modes=%v err=%v", lane, modes, err)
	}
	bindings[1].BillingLaneID = "other-payer"
	if _, _, err = EffectiveRoutePolicy(route, bindings); !errors.Is(err, ErrRoutePolicyUnresolved) {
		t.Fatalf("conflicting legacy payers inferred a policy: %v", err)
	}
	if _, _, err = EffectiveRoutePolicy(route, nil); !errors.Is(err, ErrRoutePolicyUnresolved) {
		t.Fatalf("empty legacy route inferred a policy: %v", err)
	}
}
