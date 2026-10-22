package usage

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func accumulateTokenCoverage(t *seam.UsageTokenCoverage, v seam.UsageAttemptView) {
	if v.NoEffectQualified && v.EffectAt == nil {
		return
	}
	if v.FinishedAt == nil {
		t.PendingAttempts++
		return
	}
	inputGap, outputGap := tokenCounterGaps(v)
	if inputGap {
		t.InputGapAttempts++
	}
	if outputGap {
		t.OutputGapAttempts++
	}
}

func tokenCounterGaps(v seam.UsageAttemptView) (bool, bool) {
	if v.FinishedAt == nil || (v.NoEffectQualified && v.EffectAt == nil) {
		return false, false
	}
	if v.EffectAt == nil && v.DispatchedAt == nil && !v.Attribution.Historical {
		return false, false // No provider effect was reserved for this admission.
	}
	inputGap := v.Counters.InputTokens == nil
	outputGap := v.Counters.OutputTokens == nil
	o := v.LastObservation
	historicalFinalCounts := v.Attribution.Historical && v.Outcome == "completed" &&
		!inputGap && !outputGap && v.Reason == "historical_receipt_partial_no_dispatch_intent"
	if v.Coverage != "complete" && !historicalFinalCounts {
		switch {
		case o == nil:
			// Historical terminal receipts can carry complete numeric request
			// counts without a separately imported observation.
			if v.Outcome != "completed" {
				outputGap = true
			}
		case o.Scope == "thread_cumulative":
			// An unqualified thread baseline or unfinished native turn leaves
			// the request attribution incomplete, even when Last is numeric.
			inputGap, outputGap = true, true
		case o.Source == "anthropic.messages.usage":
			// message_start fixes the input count. Output is cumulative while
			// streaming and is final only after the adapter's terminal read.
			outputGap = outputGap || strings.Split(o.Reason, ";")[0] != "complete"
		default:
			outputGap = outputGap || !o.Complete
		}
	}
	return inputGap, outputGap
}
