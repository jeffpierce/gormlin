package bridge

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/contextwindow"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A conversation estimate is already "estimated". Only the next-request
// source proves we replaced it. On failure retain the target's window and
// the estimator's cause, never the superseded count or its attribution.
func replaceStaleCount(ctx context.Context, deps Deps, target contextwindow.Target, stale seam.ContextWindowMeasurement, reason string) (seam.ContextWindowMeasurement, string) {
	estimate := nextRequestEstimate(ctx, deps, target, stale, nil)
	if estimate.MeasurementSource == seam.ContextMeasurementNextRequestEstimate {
		estimate.Reason = reason
		return estimate, "estimated"
	}
	estimate.Status, estimate.MeasurementSource = seam.ContextStatusUnavailable, ""
	estimate.InputTokens, estimate.AttemptID, estimate.ObservedAt = nil, "", nil
	return estimate, estimate.Reason
}

// replaceOtherModelCount keeps the meter from dividing another model's counted
// request by this target's window. The guide a request carries depends on the
// window (full guide on a large one, its first section on a 4,096-token
// runner), so a count made on a different model is the wrong size in either
// direction. The target's own next-request estimate replaces it; when none can
// be made (active operation, native context, unreadable settings) the meter
// shows the target's window with no figure and the reason, never the stale count.
func replaceOtherModelCount(ctx context.Context, deps Deps, target contextwindow.Target, stale seam.ContextWindowMeasurement) seam.ContextWindowMeasurement {
	estimate, outcome := replaceStaleCount(ctx, deps, target, stale, seam.ContextReasonOtherModelCountReplaced)
	if deps.Log != nil {
		deps.Log.Debug("context meter replaced another model's count", "module", "bridge", "conversation_id", target.ConversationID,
			"stale_usage_attempt_id", stale.AttemptID, "stale_usage_observed_at", stale.ObservedAt,
			"stale_input_tokens", tokenCount(stale.InputTokens), "estimate_input_tokens", tokenCount(estimate.InputTokens),
			"model_id", estimate.ModelID, "window_tokens", tokenCount(estimate.WindowTokens), "outcome", outcome,
			"effect", "meter counts the target's next request, not the other model's request")
	}
	return estimate
}
