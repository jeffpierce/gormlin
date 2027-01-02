package message

import (
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// withStandingWindow is req sized against window for an estimate: the built-in
// guide shrinks on a small window (provider.StandingGuideWindow), so every
// estimate made before a request's budget is attached to it must say which
// window it counts for, or it counts a guide the request will not carry.
func withStandingWindow(req seam.DispatchRequest, window int64) seam.DispatchRequest {
	req.ContextBudget = &seam.DispatchContextBudget{WindowTokens: window}
	return req
}

// logStandingGuide records the guide form a prepared request carries, beside
// the preparation budget line: the same choice the adapter makes from the same
// window (an observed smaller runner can still pick a shorter form there).
func (a *Authority) logStandingGuide(job *dispatchJob, req seam.DispatchRequest) {
	_, sel := provider.StandingInstructionsForWindow(req, provider.StandingGuideWindow(req))
	if sel.Variant == "" {
		return
	}
	a.log.Debug("message: standing guide for prepared request", "module", "message", "decision_point", "standing_guide_window",
		"operation_id", job.op.operationID, "conversation_id", job.cmd.ConversationID, "variant", sel.Variant, "cause", sel.Cause,
		"window_tokens", sel.WindowTokens, "guide_bytes", sel.GuideBytes, "standing_tokens", sel.StandingTokens)
}
