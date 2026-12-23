package message

import (
	"math"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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
// contextSummaryBudget keeps provider-token bounds separate from the local
// estimator's units. Scale is an estimate, not proof of provider token counts.
type contextSummaryBudget struct {
	Window            int64
	ProviderWindow    int64
	PreparationWindow int64
	KeepTail          int64
	FinalFitLimit     int64
	Scale             float64
	Cuts              int
	RequestLimit      int64
	RecoveryBound     bool
}

const contextSummaryBudgetVersion = "provider-estimator-v1"

func contextSummaryWindow(window, outputTokens, estimatedBefore int64, m seam.ContextWindowMeasurement, overflow bool, keepTail, fitLimit int64) contextSummaryBudget {
	realWindow := window
	if !overflow && m.WindowModelLimitTokens != nil && *m.WindowModelLimitTokens > window {
		realWindow += min(outputTokens, *m.WindowModelLimitTokens-window)
	}
	scale := 1.0
	if !overflow && m.InputTokens != nil && *m.InputTokens > 0 && estimatedBefore > *m.InputTokens {
		scale = min(float64(estimatedBefore)/float64(*m.InputTokens), contextSummaryMaxEstimateScale)
	}
	return contextSummaryBudget{Window: scaledSummaryTokens(realWindow, scale), ProviderWindow: realWindow,
		PreparationWindow: window, KeepTail: keepTail, FinalFitLimit: fitLimit, Scale: scale, RecoveryBound: overflow}
}

func scaledSummaryTokens(tokens int64, scale float64) int64 {
	if tokens <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 {
		return 0
	}
	value := float64(tokens) * scale
	if value >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return int64(value)
}

func (b contextSummaryBudget) requestWindow() int64 {
	if b.RequestLimit > 0 {
		return min(b.RequestLimit, b.ProviderWindow)
	}
	return b.ProviderWindow
}

func (b contextSummaryBudget) inputLimit(outputTokens int64) int64 {
	if outputTokens <= 0 || outputTokens >= b.requestWindow() {
		return 0
	}
	return scaledSummaryTokens(b.requestWindow()-outputTokens, b.Scale)
}

func (b contextSummaryBudget) valid() bool {
	return b.ProviderWindow >= b.PreparationWindow && b.PreparationWindow > 0 &&
		b.KeepTail >= 0 && b.KeepTail <= b.PreparationWindow && b.FinalFitLimit > 0 && b.FinalFitLimit <= b.PreparationWindow &&
		b.Cuts >= 0 && b.Cuts <= maxSummaryCuts && b.RequestLimit >= 0 && b.RequestLimit <= b.ProviderWindow &&
		b.Scale > 0 && b.Scale <= contextSummaryMaxEstimateScale &&
		!math.IsNaN(b.Scale) && b.Window == scaledSummaryTokens(b.ProviderWindow, b.Scale) &&
		(!b.RecoveryBound || (b.ProviderWindow == b.PreparationWindow && b.Scale <= 1))
}
