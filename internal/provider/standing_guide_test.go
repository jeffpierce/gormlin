package provider_test

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The guide is sized by the window preparation budgeted the request against,
// so an estimate made with that budget counts what the adapter will send, and
// a request with no budget keeps the whole guide.
func TestStandingGuideFollowsBudgetedWindow(t *testing.T) {
	ordinary := seam.DispatchRequest{Binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary}}
	budgeted := func(req seam.DispatchRequest, window int64) seam.DispatchRequest {
		req.ContextBudget = &seam.DispatchContextBudget{WindowTokens: window}
		return req
	}
	whole := provider.RequestStandingInstructions(ordinary)

	for _, c := range []struct {
		window  int64
		variant string
	}{{0, provider.StandingGuideFull}, {1024, provider.StandingGuideNone}, {4096, provider.StandingGuidePrefix}, {131072, provider.StandingGuideFull}} {
		text, sel := provider.StandingInstructionsForWindow(budgeted(ordinary, c.window), c.window)
		if sel.Variant != c.variant {
			t.Fatalf("window %d chose %q (%s), want %q", c.window, sel.Variant, sel.Cause, c.variant)
		}
		if !strings.Contains(text, "Current standing-agent block: none.") {
			t.Fatalf("window %d lost the revocation framing", c.window)
		}
		if c.variant == provider.StandingGuideFull && text != whole {
			t.Fatalf("window %d changed the whole guide", c.window)
		}
	}

	small := budgeted(ordinary, 4096)
	if got, full := contextplan.Estimate(small), contextplan.Estimate(ordinary); got >= full || got > 4096/4 {
		t.Fatalf("estimate at a 4096 window is %d tokens (whole guide %d); it must fit a quarter of the window", got, full)
	}
	native := small
	native.Binding.ExecutionMode = seam.ExecutionModeNativeAgent
	if got := provider.RequestStandingInstructions(native); got != whole {
		t.Fatalf("a native thread's instructions were shortened: %d bytes, want %d", len(got), len(whole))
	}
	for name, req := range map[string]seam.DispatchRequest{"bare": budgeted(seam.DispatchRequest{}, 4096),
		"summary": budgeted(seam.DispatchRequest{Binding: ordinary.Binding, Purpose: "context_compaction"}, 4096)} {
		if got := provider.RequestStandingInstructions(req); got != "" {
			t.Fatalf("%s request carries %d bytes of instructions", name, len(got))
		}
	}
}