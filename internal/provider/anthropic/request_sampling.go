package anthropic

import (
	"math"
	"strings"
)

// TemperatureDecision records what happened to the shared Temperature setting
// on this Claude request. Requested is the accepted setting (nil when none);
// Sent is what reached the wire (nil when omitted, which means the provider
// default of 1).
type TemperatureDecision struct {
	Requested *float64
	Sent      *float64
	Reason    string
}

// samplingModelPrefixes are the Claude models that still accept a temperature
// (vendor table, claude-api skill "Thinking & Effort": Opus/Sonnet 4.6, Haiku
// 4.5 and older). Opus 4.7 and later, every 5.x model, Fable and Mythos reject
// a non-default temperature with HTTP 400, so an unlisted model gets none: an
// unapplied tuning preference is logged, a broken conversation is not.
var samplingModelPrefixes = []string{
	"claude-opus-4-6", "claude-sonnet-4-6", "claude-haiku-4-5", "claude-sonnet-4-5",
	"claude-opus-4-5", "claude-opus-4-1", "claude-opus-4-0", "claude-opus-4-2025",
	"claude-sonnet-4-0", "claude-sonnet-4-2025", "claude-3-",
}

func modelAcceptsSampling(model string) bool {
	for _, prefix := range samplingModelPrefixes {
		if strings.HasPrefix(model, prefix) {
			return true
		}
	}
	return false
}

// decideTemperature applies Temperature only where Anthropic accepts it: a
// model that still takes sampling parameters, on a request without thinking
// (thinking requires the default), within Anthropic's 0-1 range. Every other
// case omits the field, so the request runs at the provider default instead of
// failing; the reason is logged by the codec.
func decideTemperature(model string, requested *float64, thinking *thinkingConfig) TemperatureDecision {
	decision := TemperatureDecision{Requested: requested}
	switch {
	case requested == nil:
		decision.Reason = "not_configured"
	case math.IsNaN(*requested) || math.IsInf(*requested, 0) || *requested < 0:
		decision.Reason = "invalid_value"
	case *requested == 1:
		decision.Reason = "provider_default"
	case thinking != nil && (thinking.Type == "adaptive" || thinking.Type == "enabled"):
		decision.Reason = "thinking_requires_default"
	case !modelAcceptsSampling(model):
		decision.Reason = "model_rejects_sampling"
	case *requested > 1:
		decision.Reason = "above_anthropic_maximum"
	default:
		value := *requested
		decision.Sent, decision.Reason = &value, "applied"
	}
	return decision
}

// Degraded reports whether a configured value was left off the wire.
func (d TemperatureDecision) Degraded() bool {
	return d.Requested != nil && d.Sent == nil && d.Reason != "provider_default"
}
