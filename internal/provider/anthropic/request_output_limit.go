package anthropic

import "github.com/jeffpierce/gormlin/internal/seam"

// MaxTokensDecision records the reply ceiling sent for this request. Requested
// is the accepted setting; Sent is what reached the wire; OutputLimit is the
// model's listed output limit (0 when the route did not list one).
type MaxTokensDecision struct {
	Requested   int
	Sent        int
	OutputLimit int64
	Clamped     bool
}

// clampMaxTokens lowers max_tokens to the model's discovered output limit.
// Anthropic rejects a larger value with HTTP 400 on every request, so the
// clamp keeps the conversation working at the most the model can produce.
func clampMaxTokens(requested int, capabilities *seam.ModelCapabilities) MaxTokensDecision {
	decision := MaxTokensDecision{Requested: requested, Sent: requested}
	if capabilities == nil || capabilities.OutputTokenLimit == nil || *capabilities.OutputTokenLimit <= 0 {
		return decision
	}
	decision.OutputLimit = *capabilities.OutputTokenLimit
	if int64(requested) > decision.OutputLimit {
		decision.Sent, decision.Clamped = int(decision.OutputLimit), true
	}
	return decision
}
