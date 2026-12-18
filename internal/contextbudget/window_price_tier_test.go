package contextbudget

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The project lead's 2026-10-21 ruling is a shared contract: the meter, keyframe and
// compaction all read this cap, and the opt-in in force re-decides it.
func TestLongContextPriceTierCapFollowsTheOptInInForce(t *testing.T) {
	installPriceLines(t, fakePriceLines{snapshot: true})
	in := WindowInput{RouteTypeID: providerconfig.RouteTypeOpenAIAPIHTTP, VendorModelID: "gpt-6-luna"}
	var m seam.ContextWindowMeasurement
	ResolveWindow(in).Apply(&m)
	if *m.WindowTokens != 272_000 || m.WindowCapped != seam.ContextWindowCappedLongContextPricing ||
		*m.WindowModelLimitTokens != 922_000 || *m.WindowPriceTierTokens != 272_000 || m.WindowLongContextOptIn {
		t.Fatalf("default must compact under the tier: %+v", m)
	}
	used := int64(100_000)
	m.Status, m.InputTokens = "observed", &used
	opted := ApplyContextBudget(m, seam.ContextBudgetSnapshot{Source: seam.ContextBudgetCurrent,
		RequestSettings: &seam.ModelRequestSettings{MaxTokens: 8192, FullInputWindow: true}})
	if *opted.WindowTokens != 922_000 || opted.WindowCapped != "" || !opted.WindowLongContextOptIn || *opted.UsableTokens != 781_800 {
		t.Fatalf("opt-in in force must restore the full window: %+v", opted)
	}
	capped := ApplyContextBudget(opted, seam.ContextBudgetSnapshot{Source: seam.ContextBudgetCurrent,
		RequestSettings: &seam.ModelRequestSettings{MaxTokens: 128_000}})
	if *capped.WindowTokens != 272_000 || *capped.UsableTokens != 196_800 {
		t.Fatalf("opt-out in force must cap again: %+v", capped)
	}
	// A model without a tier, and an inventory limit under the tier, are untouched.
	for _, other := range []WindowInput{{RouteTypeID: in.RouteTypeID, VendorModelID: "gpt-5-mini"},
		{RouteTypeID: in.RouteTypeID, VendorModelID: "gpt-6-luna", Provider: 128_000,
			ProviderSource: seam.ContextWindowSourceRouteInventory}} {
		if w := ResolveWindow(other); w.Capped != "" || w.PriceTier != 0 {
			t.Fatalf("%s: unexpected tier %+v", other.VendorModelID, w)
		}
	}
}
