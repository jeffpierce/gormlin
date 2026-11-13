package message

import "github.com/jeffpierce/gormlin/internal/seam"

// contextSummaryMaxEstimateScale bounds how far a provider count may stretch
// the local estimate when sizing a summary request.
const contextSummaryMaxEstimateScale = 4.0

// contextSummaryWindow is the window, in the local estimator's units, that one
// summary request may fill, and the estimate-per-provider-token ratio it used.
//
// A compaction that took 4 min 32 s (project lead, 2026-11-10) summarised 1.65 MB in
// ten requests one after another. The provider had counted the conversation at
// 248,088 tokens; the local estimate said 805,652, and each request was sized
// from the estimate. Two facts make one request enough there:
//   - the provider's count of this conversation calibrates the estimate, so
//     the budget is stretched by estimate/observed (at most 4x);
//   - a window capped at a long-context price tier bounds the input, not the
//     reply: where the model's own limit has room, the reply reserve sits on
//     top of the window instead of being taken out of it.
//
// Cost: a chunk denser in tokens than the conversation's average can exceed
// the price tier and be billed at the long-context rate for that one request;
// the model's own limit still bounds it.
func contextSummaryWindow(window, outputTokens, estimatedBefore int64, m seam.ContextWindowMeasurement) (int64, float64) {
	realWindow := window
	if m.WindowModelLimitTokens != nil && *m.WindowModelLimitTokens > window {
		realWindow = min(*m.WindowModelLimitTokens, window+outputTokens)
	}
	scale := 1.0
	if m.InputTokens != nil && *m.InputTokens > 0 && estimatedBefore > *m.InputTokens {
		scale = min(float64(estimatedBefore)/float64(*m.InputTokens), contextSummaryMaxEstimateScale)
	}
	return int64(float64(realWindow) * scale), scale
}
