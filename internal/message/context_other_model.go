package message

import (
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// replaceOtherModelCount stops preparation from reporting, or compacting on,
// another model's counted request. The guide a request carries depends on the
// window it is sent into, so the count made on the previous model is the wrong
// size for this target in both directions (a full-guide count against a
// 4,096-token runner, a short count against a full-guide model). The prepared
// request is counted against the target's window instead, from the projection
// already in hand (saved summary included; no transcript read).
func (a *Authority) replaceOtherModelCount(job *dispatchJob, projected seam.DispatchRequest,
	m seam.ContextWindowMeasurement, window int64) seam.ContextWindowMeasurement {
	tools, _ := job.deliveredToolTokens(window)
	estimate := contextplan.Estimate(withStandingWindow(projected, window)) + tools
	stale := m
	m.Status, m.MeasurementSource, m.Reason = seam.ContextStatusEstimated, seam.ContextMeasurementLocalEstimate, seam.ContextReasonOtherModelCountReplaced
	m.InputTokens, m.AttemptID, m.ObservedAt = &estimate, "", nil
	a.log.Info("message.context_measurement_replaces_other_model_count", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, "trace_id", job.op.traceID, "conversation_id", job.cmd.ConversationID,
		"stale_usage_attempt_id", stale.AttemptID, "stale_usage_observed_at", stale.ObservedAt,
		"stale_input_tokens", observedCounterValue(stale.InputTokens), "estimated_input_tokens", estimate,
		"model_id", m.ModelID, "window_tokens", window, "window_source", m.WindowSource,
		"effect", "keyframe and compaction decision use the target's prepared request, not the other model's count")
	return m
}
