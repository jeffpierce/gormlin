package usagevaluation

import (
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Bases pricing records for the band it chose (pricing planBands).
const (
	bandBasisRequestInput = "request_input_tokens"
	bandBasisLastRequest  = "last_request_input_tokens"
	bandBasisTurnBound    = "turn_input_bound"
	bandBasisUnreported   = "request_size_unreported"
)

// recordedBand restores what decided the input-size band a recorded line was
// priced in, the request input size it was decided from, and whether that
// request was above the threshold, by the rule pricing applies: a line whose
// counters sum a native turn (thread_cumulative) is banded by its last single
// request, any other line by its own input tokens. The line keeps only the
// band and its threshold.
func recordedBand(rc *seam.UsageRecordedCost, view seam.UsageAttemptView) (basis string, size *int64, above bool) {
	if rc.ContextBand != "short_context" && rc.ContextBand != "long_context" {
		input := view.Counters.InputTokens
		return "", nil, input != nil && rc.ContextThresholdTokens != nil && *input > *rc.ContextThresholdTokens
	}
	basis, size = bandBasisRequestInput, view.Counters.InputTokens
	if o := view.LastObservation; o != nil && o.Scope == "thread_cumulative" {
		switch {
		case o.Last != nil && o.Last.InputTokens != nil:
			basis, size = bandBasisLastRequest, o.Last.InputTokens
		case size != nil && rc.ContextThresholdTokens != nil && *size <= *rc.ContextThresholdTokens:
			basis = bandBasisTurnBound
		default:
			return bandBasisUnreported, nil, false
		}
	}
	above = size != nil && rc.ContextThresholdTokens != nil && *size > *rc.ContextThresholdTokens
	return basis, size, above
}

// pricedAsOneRequest reports a line recorded when a native turn's summed
// input decided its band: the whole turn was priced in the higher band
// although no single request in it is known to be above the threshold. Its
// recorded amount is not the published price of what was sent, so the line
// is valued again by the per-request rule.
func pricedAsOneRequest(rc *seam.UsageRecordedCost, view seam.UsageAttemptView) bool {
	o := view.LastObservation
	if rc.ContextBand != "long_context" || rc.ContextThresholdTokens == nil || o == nil || o.Scope != "thread_cumulative" {
		return false
	}
	return o.Last == nil || o.Last.InputTokens == nil || *o.Last.InputTokens <= *rc.ContextThresholdTokens
}

func lastInput(o *seam.UsageObservation) *int64 {
	if o == nil || o.Last == nil {
		return nil
	}
	return o.Last.InputTokens
}

func tokenText(v *int64) string {
	if v == nil {
		return "unobserved"
	}
	return strconv.FormatInt(*v, 10)
}
