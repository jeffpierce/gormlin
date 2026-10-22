package anthropic

import "github.com/jeffpierce/gormlin/internal/seam"

// ContextSummaryPurpose is seam.DispatchRequest.Purpose for the host's context
// compaction summary request (internal/message/context_summary_request.go).
// The host reserves at least 2048 tokens (normally a quarter of its context
// window), and Claude's thinking shares that budget. The codec disables
// thinking where the model accepts it, then uses the lowest advertised effort
// on models that cannot turn thinking off.
const ContextSummaryPurpose = "context_compaction"

// EffortDecision records the output_config.effort for one request. Requested
// is the accepted effort ("" = provider default); Sent is what reached the wire
// ("" = omitted). Reason is set only when the codec changed it.
type EffortDecision struct {
	Requested string
	Sent      string
	Reason    string
}

// Lowered reports whether the codec sent a different effort than accepted.
func (d EffortDecision) Lowered() bool { return d.Reason != "" }

// summaryEffort reports the accepted and sent values for this summary pass.
func summaryEffort(input RequestInput, requested, sent string) EffortDecision {
	decision := EffortDecision{Requested: requested, Sent: sent}
	if input.Purpose == ContextSummaryPurpose && requested != sent {
		decision.Reason = "context_summary_lowest_valid_effort"
		if input.ContextSummaryRetry {
			decision.Reason = "context_summary_retry_lowest_valid_effort"
		}
	}
	return decision
}

func lowestAnthropicEffort(input RequestInput, fallback string) string {
	if input.Capabilities != nil && input.Capabilities.Effort != nil {
		levels := seam.AdvertisedEffortLevels(input.Capabilities.Effort).Levels
		for _, level := range []string{"minimal", "low", "medium", "high", "max"} {
			if containsLevel(levels, level) {
				return level
			}
		}
		if input.Capabilities.Effort.Supported != nil && !*input.Capabilities.Effort.Supported {
			return ""
		}
	}
	if fallback == "minimal" || fallback == "low" {
		return fallback
	}
	return "low"
}

func containsLevel(levels []string, level string) bool {
	for _, candidate := range levels {
		if candidate == level {
			return true
		}
	}
	return false
}
