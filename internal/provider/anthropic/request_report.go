package anthropic

import (
	"strconv"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// BuildReport is what the request builder decided for one Claude request, so
// the codec can log every adjustment it made to the accepted settings with the
// operation's identity. It carries numbers and closed reason codes only.
type BuildReport struct {
	MaxTokens   MaxTokensDecision
	Temperature TemperatureDecision
	Thinking    ThinkingDecision
	Effort      EffortDecision
	// GeneratedImages: how earlier generated images in history were carried.
	GeneratedImages provider.GeneratedImageReplay
	// Omitted: what the messages left out of the history (history_projection.go).
	Omitted OmittedParts
}

// Adjustments is the receipt form of every accepted setting this request does
// not carry as accepted, plus completed-turn reasoning the history projection
// left out because Anthropic enforces preserved thinking for this account and
// model. An empty result means the request carries every setting as accepted.
func (r BuildReport) Adjustments(projection HistoryProjection) []seam.RequestAdjustment {
	var out []seam.RequestAdjustment
	if r.Temperature.Degraded() {
		out = append(out, seam.RequestAdjustment{Setting: "temperature", Decision: "omitted",
			Reason: r.Temperature.Reason, Requested: strconv.FormatFloat(*r.Temperature.Requested, 'g', -1, 64)})
	}
	if r.MaxTokens.Clamped {
		out = append(out, seam.RequestAdjustment{Setting: "max_tokens", Decision: "lowered",
			Reason: "model_output_limit", Requested: strconv.Itoa(r.MaxTokens.Requested), Sent: strconv.Itoa(r.MaxTokens.Sent)})
	}
	if r.Thinking.NotApplied {
		sent := r.Thinking.Mode
		if sent == "none" {
			sent = "omitted" // no thinking parameter; a model that always thinks still does
		}
		out = append(out, seam.RequestAdjustment{Setting: "thinking", Decision: "not_applied",
			Reason: r.Thinking.Reason, Requested: r.Thinking.Requested, Sent: sent})
	}
	if r.Effort.Lowered() {
		requested := r.Effort.Requested
		if requested == "" {
			requested = seam.ProviderDefaultEffort
		}
		out = append(out, seam.RequestAdjustment{Setting: "effort", Decision: "lowered",
			Reason: r.Effort.Reason, Requested: requested, Sent: r.Effort.Sent})
	}
	if projection.BindingEnforced > 0 {
		out = append(out, seam.RequestAdjustment{Setting: "reasoning_replay", Decision: "omitted",
			Reason: "binding_enforced", Count: projection.BindingEnforced})
	}
	return out
}
