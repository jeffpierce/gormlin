package contextbudget

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The meter, keyframe and proactive compaction share this order; there is
// always a window, so compaction is never disabled for want of a limit.
func TestResolveWindowOrderAlwaysYieldsAWindow(t *testing.T) {
	installPriceLines(t, fakePriceLines{snapshot: true})
	configured := int64(500_000)
	openai := providerconfig.RouteTypeOpenAIAPIHTTP
	cases := []struct {
		name   string
		in     WindowInput
		tokens int64
		source string
	}{
		{"inventory wins", WindowInput{RouteTypeID: openai, VendorModelID: "gpt-6-luna", Provider: 128_000,
			ProviderSource: seam.ContextWindowSourceRouteInventory, Configured: &configured}, 128_000, seam.ContextWindowSourceRouteInventory},
		{"openai docs for the exact model, capped at the price tier", WindowInput{RouteTypeID: openai, VendorModelID: "gpt-6-luna",
			MissingReason: "model_input_limit_unavailable", Configured: &configured}, 272_000, seam.ContextWindowSourceVendorDocumented},
		{"openai docs, full window by account opt-in", WindowInput{RouteTypeID: openai, VendorModelID: "gpt-6-luna",
			MissingReason: "model_input_limit_unavailable", FullInputWindow: true}, 922_000, seam.ContextWindowSourceVendorDocumented},
		{"no family matching", WindowInput{RouteTypeID: openai, VendorModelID: "gpt-6-luna-preview",
			Configured: &configured}, configured, seam.ContextWindowSourceConfigured},
		{"docs only on the vendor's own route", WindowInput{RouteTypeID: "RT-OLLAMA-LOCAL-PROXY", VendorModelID: "gpt-6-luna"},
			DefaultWindowTokens, seam.ContextWindowSourceGormlinDefault},
	}
	for _, c := range cases {
		got := ResolveWindow(c.in)
		if got.Tokens != c.tokens || got.Source != c.source || (c.source != seam.ContextWindowSourceRouteInventory && got.Reason == "") {
			t.Fatalf("%s: got %+v", c.name, got)
		}
	}
	// Settings-derived windows follow the settings in force, not the request's.
	window := DefaultWindowTokens
	m := seam.ContextWindowMeasurement{Status: "observed", WindowTokens: &window,
		WindowSource: seam.ContextWindowSourceGormlinDefault, WindowSourceReason: "model_input_limit_unavailable"}
	m = ApplyContextBudget(m, seam.ContextBudgetSnapshot{Source: seam.ContextBudgetCurrent,
		RequestSettings: &seam.ModelRequestSettings{MaxTokens: 8192, ContextWindowTokens: &configured}})
	if m.WindowSource != seam.ContextWindowSourceConfigured || *m.WindowTokens != configured || m.UsableTokens == nil {
		t.Fatalf("configured window did not replace the default: %+v", m)
	}
}

func TestResolveWindowOperatorOverrideWinsWithinTheModelMaximum(t *testing.T) {
	configured, larger := int64(64_000), int64(200_000)
	input := WindowInput{RouteTypeID: "RT-OLLAMA-LOCAL-PROXY", VendorModelID: "gemma4:e2b-it-qat",
		Provider: 131_072, ProviderSource: seam.ContextWindowSourceRouteInventory, Configured: &configured}
	if got := ResolveWindow(input); got.Tokens != configured || got.Source != seam.ContextWindowSourceConfigured ||
		got.Reason != "operator_configured_override" || got.ModelLimit != 131_072 {
		t.Fatalf("configured operator window did not override the model estimate: %+v", got)
	}
	input.Configured = &larger
	if got := ResolveWindow(input); got.Tokens != 131_072 || got.Source != seam.ContextWindowSourceRouteInventory {
		t.Fatalf("configured window exceeded the model maximum: %+v", got)
	}
}
