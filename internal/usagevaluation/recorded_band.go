package usagevaluation

import "github.com/jeffpierce/gormlin/internal/seam"

// bandBasisRequestInput is the basis pricing records when a request's band
// came from its own input tokens (pricing applyBandReceipt).
const bandBasisRequestInput = "request_input_tokens"

// recordedBand restores the input-size band a recorded line was priced in.
// The line keeps only the band and its threshold; whether the request was
// above the threshold is the same comparison pricing makes, on the line's
// own input tokens.
func recordedBand(rc *seam.UsageRecordedCost, inputTokens *int64) (basis string, above bool) {
	if rc.ContextBand == "short_context" || rc.ContextBand == "long_context" {
		basis = bandBasisRequestInput
	}
	above = inputTokens != nil && rc.ContextThresholdTokens != nil && *inputTokens > *rc.ContextThresholdTokens
	return basis, above
}
