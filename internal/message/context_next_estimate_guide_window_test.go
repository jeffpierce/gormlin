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
