package ollama

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// standingWindow is the window the built-in guide is sized against: the
// smaller of what the runner was observed to load (else the num_ctx Gormlin
// planned) and what context preparation budgeted, so the body never carries
// more guide than preparation counted, and a runner smaller than the plan
// shrinks it. 0 means neither is known.
func (p *requestPlan) standingWindow(req seam.DispatchRequest) int64 {
	return provider.SmallerWindow(p.window.contextTokensForDecision(), provider.StandingGuideWindow(req))
}

// standingWindowSource names which evidence standingWindow used.
func (p *requestPlan) standingWindowSource(req seam.DispatchRequest) string {
	decision, budget := p.window.contextTokensForDecision(), provider.StandingGuideWindow(req)
	switch {
	case decision > 0 && (budget <= 0 || decision <= budget):
		return p.window.contextDecisionBasis()
	case budget > 0:
		return "preparation_budget"
	}
	return "unknown"
}

// logStandingGuide records which form of the built-in guide the encoded body
// carries and why: sizes and causes only, never text.
func (p *requestPlan) logStandingGuide(ctx context.Context, log *slog.Logger, req seam.DispatchRequest) {
	sel := p.standing
	if sel.Variant == "" || !log.Enabled(ctx, slog.LevelDebug) {
		return
	}
	log.DebugContext(ctx, "ollama standing guide selected", "decision_point", "standing_guide_window",
		"variant", sel.Variant, "cause", sel.Cause, "window_tokens", sel.WindowTokens, "window_source", p.standingWindowSource(req),
		"observed_runner_context_window", p.window.observedTokens, "planned_context_window", p.window.numCtx,
		"preparation_budget_window", provider.StandingGuideWindow(req), "guide_bytes", sel.GuideBytes,
		"standing_bytes", sel.StandingBytes, "standing_tokens", sel.StandingTokens, "tools_withheld", p.tools.withheld)
}
