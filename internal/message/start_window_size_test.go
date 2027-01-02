package message

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// First run's model list counts the start conversation once per execution mode,
// but the guide it carries depends on each listed model's window. A small model
// listed after a large one must be sized with the short guide, a large one after
// a small one with the whole guide, and each must match counting the request
// again on that window - without another transcript read.
func TestStartSizeResizesGuidePerWindow(t *testing.T) {
	small, large := int64(4096), int64(262144)
	req := seam.DispatchRequest{Binding: testBinding()}
	counted := func(window int64) startSize {
		sized := withStandingWindow(req, window)
		return startSize{tokens: contextplan.Estimate(sized), request: sized}
	}
	within := func(got, want int64) bool { return got >= want-1 && got <= want+1 }

	fromLarge := counted(large)
	tokens, adjust := fromLarge.at(small)
	if want := contextplan.Estimate(withStandingWindow(req, small)); !within(tokens, want) || adjust >= 0 {
		t.Fatalf("large count %d resized to a %d window is %d (adjust %d), counting it there gives %d", fromLarge.tokens, small, tokens, adjust, want)
	}
	if tokens, adjust := fromLarge.at(large); tokens != fromLarge.tokens || adjust != 0 {
		t.Fatalf("same window changed the count: %d (adjust %d), want %d", tokens, adjust, fromLarge.tokens)
	}
	if tokens, adjust := fromLarge.at(0); tokens != fromLarge.tokens || adjust != 0 {
		t.Fatalf("unknown window changed the count: %d (adjust %d)", tokens, adjust)
	}

	fromSmall := counted(small)
	tokens, adjust = fromSmall.at(large)
	if want := contextplan.Estimate(withStandingWindow(req, large)); !within(tokens, want) || adjust <= 0 {
		t.Fatalf("small count %d resized to a %d window is %d (adjust %d), counting it there gives %d", fromSmall.tokens, large, tokens, adjust, want)
	}

	native := req
	native.Binding.ExecutionMode = seam.ExecutionModeNativeAgent
	fromNative := startSize{tokens: contextplan.Estimate(withStandingWindow(native, large)), request: withStandingWindow(native, large)}
	if tokens, adjust := fromNative.at(small); tokens != fromNative.tokens || adjust != 0 {
		t.Fatalf("a native thread composes its own instructions, but the count moved to %d (adjust %d)", tokens, adjust)
	}
	if tokens, adjust := (startSize{tokens: 7, cause: "estimate_unavailable"}).at(small); tokens != 7 || adjust != 0 {
		t.Fatalf("an uncounted size was adjusted: %d (adjust %d)", tokens, adjust)
	}
	t.Logf("start size: %d tokens counted at %d, %d at %d", fromLarge.tokens, large, fromSmall.tokens, small)
}

// A window the caller already resolved (the pool member the meter divides by,
// a listed model's window) is the one the estimate counts, not a second
// resolution of the same evidence; the operator's own smaller bound still wins.
func TestEstimateCountsGivenWindow(t *testing.T) {
	a := &Authority{log: slog.New(slog.NewJSONHandler(&continuationLog{}, nil))}
	req := seam.DispatchRequest{Binding: testBinding()}
	window, source := a.estimateRequestWindow(context.Background(), req, "conversation-1", 4096)
	if window != 4096 || source != "caller_resolved" {
		t.Fatalf("given 4096 resolved to %d (%s)", window, source)
	}
	bound := int64(2048)
	req.RequestSettings = &seam.ModelRequestSettings{ContextWindowTokens: &bound}
	if window, _ := a.estimateRequestWindow(context.Background(), req, "conversation-1", 262144); window != bound {
		t.Fatalf("given 262144 under a configured %d bound resolved to %d", bound, window)
	}
}
