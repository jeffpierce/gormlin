package message

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The Chat meter's next-request estimate decides compaction, so it must count
// the guide form the request will carry: on a 4,096-token measured window the
// whole guide overflows the window (79854cee9; prepared requests carry the
// first section already), while a normal window keeps today's bytes. Without
// any window Gormlin keeps the whole guide instead of inventing a small one,
// and the operator's own configured bound still applies when it is smaller.
func TestNextRequestEstimateCountsGuideForSmallWindow(t *testing.T) {
	small, large := int64(4096), int64(262144)
	measured := small
	a := &Authority{log: slog.New(slog.NewJSONHandler(&continuationLog{}, nil))}
	a.readContextWindow = func(_ context.Context, id seam.OpaqueID, _ seam.BindingCoordinate, _ *seam.RouteModelCoordinate) seam.ContextWindowMeasurement {
		return seam.ContextWindowMeasurement{ConversationID: id, WindowTokens: &measured, WindowSource: seam.ContextWindowSourcePlannedRequest}
	}
	estimate := func(req seam.DispatchRequest) (int64, string, provider.StandingGuideSelection, int64) {
		window, source := a.estimateRequestWindow(context.Background(), req, "conversation-1", 0)
		sized := withStandingWindow(req, window)
		_, guide := provider.StandingInstructionsForWindow(sized, provider.StandingGuideWindow(sized))
		return window, source, guide, contextplan.Estimate(sized)
	}
	req := seam.DispatchRequest{Binding: testBinding()}

	window, source, guide, smallTokens := estimate(req)
	if window != small || source != seam.ContextWindowSourcePlannedRequest {
		t.Fatalf("measured 4096 window resolved to %d (%s), want %d", window, source, small)
	}
	if guide.Variant != provider.StandingGuidePrefix {
		t.Fatalf("guide at a 4096-token window is %q (%s), want the first section", guide.Variant, guide.Cause)
	}
	if guide.StandingTokens*4 > small {
		t.Fatalf("standing text is %d tokens of a 4096-token window, over the quarter", guide.StandingTokens)
	}
	unfixed := contextplan.Estimate(req)
	if unfixed-smallTokens < small/4 {
		// The request the meter used to estimate carried no window, so it
		// counted the whole guide: this is the over-count the fix removes.
		t.Fatalf("estimate with no window is %d tokens beside the sized %d; nothing was saved", unfixed, smallTokens)
	}

	measured = large
	window, _, guide, largeTokens := estimate(req)
	if window != large {
		t.Fatalf("measured 262144 window resolved to %d", window)
	}
	if guide.Variant != provider.StandingGuideFull {
		t.Fatalf("guide at a 262144-token window is %q (%s), want the whole guide", guide.Variant, guide.Cause)
	}
	if smallTokens >= largeTokens {
		t.Fatalf("estimate at 4096 is %d tokens, at 262144 it is %d; the small window must count less guide", smallTokens, largeTokens)
	}
	if largeTokens != unfixed {
		t.Fatalf("estimate at a normal window is %d tokens, with no window %d; the whole guide must count the same", largeTokens, unfixed)
	}
	t.Logf("next-request estimate: %d tokens at a %d window, %d at %d, %d with no window", smallTokens, small, largeTokens, large, unfixed)

	// A configured window with no measurement still sizes the guide, because
	// preparation would budget the next request against it.
	configured := small
	req.RequestSettings = &seam.ModelRequestSettings{ContextWindowTokens: &configured}
	a.readContextWindow = nil
	window, source, guide, _ = estimate(req)
	if window != small || source != seam.ContextWindowSourceConfigured {
		t.Fatalf("configured 4096 window with no measurement resolved to %d (%s)", window, source)
	}
	if guide.Variant != provider.StandingGuidePrefix {
		t.Fatalf("guide under a configured 4096 window is %q (%s)", guide.Variant, guide.Cause)
	}

	// No evidence at all: Gormlin's default window, whole guide, no shrink.
	req.RequestSettings = nil
	window, source, guide, _ = estimate(req)
	if window != contextbudget.DefaultWindowTokens || source != seam.ContextWindowSourceGormlinDefault {
		t.Fatalf("window with no measurement and no configuration resolved to %d (%s)", window, source)
	}
	if guide.Variant != provider.StandingGuideFull {
		t.Fatalf("guide with no window evidence is %q (%s), want the whole guide", guide.Variant, guide.Cause)
	}
}

// Switching back to a model whose full window is uncapped: the last measured
// request ran under an operator-configured 4,096-token cap (source configured,
// model limit 262,144 retained as evidence). Preparation re-resolves a
// settings-derived window under the target's settings (ApplyContextBudget: no
// cap -> 262,144 route_inventory), so the next-request estimate must choose
// that same window and the full guide, not carry the old request's cap.
func TestNextRequestEstimateReverseSwitchDropsOldConfiguredCap(t *testing.T) {
	const oldCap, modelLimit = int64(4096), int64(262144)
	measured, limit, oldInput := oldCap, modelLimit, int64(812)
	a := &Authority{log: slog.New(slog.NewJSONHandler(&continuationLog{}, nil))}
	a.readContextWindow = func(_ context.Context, id seam.OpaqueID, _ seam.BindingCoordinate, _ *seam.RouteModelCoordinate) seam.ContextWindowMeasurement {
		return seam.ContextWindowMeasurement{
			ConversationID: id, Status: seam.ContextStatusObserved, MeasurementSource: seam.ContextMeasurementRouteInventory,
			Reason: "request_completed", InputTokens: &oldInput, ModelID: testBinding().VendorModelID,
			SelectedBindingID: testBindingID, WindowTokens: &measured,
			WindowSource: seam.ContextWindowSourceConfigured, WindowSourceReason: "operator_configured_override",
			WindowModelLimitTokens: &limit,
		}
	}
	req := seam.DispatchRequest{Binding: testBinding()}
	req.RequestSettings = &seam.ModelRequestSettings{MaxTokens: 2048} // no ContextWindowTokens: target sets no cap

	// Dispatch projects the same measurement through the target's settings
	// (context_compaction.go:78); that is the window preparation will budget.
	snapshot := seam.ContextBudgetSnapshot{Source: seam.ContextBudgetAccepted, RequestSettings: req.RequestSettings}
	projected := contextbudget.ApplyContextBudget(a.contextMeasurement(context.Background(), "conversation-1", req.Binding, nil), snapshot)
	if projected.WindowTokens == nil || *projected.WindowTokens != modelLimit || projected.WindowSource != seam.ContextWindowSourceRouteInventory {
		t.Fatalf("dispatch projection resolved the old configured measurement to %d (%s), want the target's %d (route_inventory)",
			observedCounterValue(projected.WindowTokens), projected.WindowSource, modelLimit)
	}
	want := *projected.WindowTokens

	window, source := a.estimateRequestWindow(context.Background(), req, "conversation-1", 0)
	if window != want || source != seam.ContextWindowSourceRouteInventory {
		t.Fatalf("next-request estimate chose %d (%s); dispatch budgets the target at %d (%s)",
			window, source, want, projected.WindowSource)
	}
	sized := withStandingWindow(req, window)
	_, guide := provider.StandingInstructionsForWindow(sized, provider.StandingGuideWindow(sized))
	if guide.Variant != provider.StandingGuideFull {
		t.Fatalf("guide under the target's %d-token window is %q (%s), want the whole guide", window, guide.Variant, guide.Cause)
	}
}

func TestGuideWindowProjectsTargetSettingsWithoutLosingEvidence(t *testing.T) {
	limit, tier, small, raised := int64(262144), int64(100000), int64(4096), int64(32768)
	for _, tc := range []struct {
		name, source          string
		measured              int64
		priceTier, configured *int64
		full                  bool
		want                  int64
	}{
		{"raised cap", seam.ContextWindowSourceConfigured, small, nil, &raised, false, raised},
		{"observed runner", seam.ContextWindowSourceNativeProvider, small, nil, nil, true, small},
		{"full opt-in", seam.ContextWindowSourceRouteInventory, tier, &tier, nil, true, limit},
		{"price line restored", seam.ContextWindowSourceRouteInventory, limit, &tier, nil, false, tier},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &Authority{}
			a.readContextWindow = func(_ context.Context, id seam.OpaqueID, _ seam.BindingCoordinate, _ *seam.RouteModelCoordinate) seam.ContextWindowMeasurement {
				return seam.ContextWindowMeasurement{ConversationID: id, WindowTokens: &tc.measured, WindowSource: tc.source,
					WindowModelLimitTokens: &limit, WindowPriceTierTokens: tc.priceTier}
			}
			req := seam.DispatchRequest{Binding: testBinding(), RequestSettings: &seam.ModelRequestSettings{
				MaxTokens: 2048, ContextWindowTokens: tc.configured, FullInputWindow: tc.full}}
			window, source := a.estimateRequestWindow(context.Background(), req, "conversation-1", 0)
			if window != tc.want || source != tc.source {
				t.Fatalf("estimate chose %d (%s), want %d (%s)", window, source, tc.want, tc.source)
			}
		})
	}
}
