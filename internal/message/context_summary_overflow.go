package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxSummaryCuts = 3

// Recalibrate from the rejected summary, not the conversation. Keep the
// preparation window intact: the provider may state a smaller request limit.
func (b *contextSummaryBudget) recalibrate(estimated, output int64, over seam.ContextOverflow) {
	if limit := over.LimitTokens; limit != nil && *limit > 0 && *limit < b.requestWindow() {
		b.RequestLimit = *limit
	}
	room := b.requestWindow() - output
	if room <= 0 {
		return
	}
	// A short tail can fill much less than its budget. Halve the actual
	// rejected request, not the window, so we never resend that whole tail.
	scale := float64(estimated) / float64(room) / 2
	if count := over.RequestedTokens; count != nil && *count > 0 {
		scale = float64(estimated) / float64(*count) * .95
		if scaledSummaryTokens(room, scale) >= estimated {
			scale = float64(estimated) / float64(room) / 2
		}
	}
	b.Scale = min(b.Scale, scale)
	b.Window = scaledSummaryTokens(b.ProviderWindow, b.Scale)
}

// All summary dispatches, including compact and output-cap retries, share
// the same per-chunk cut counter and the compaction's running calibration.
func (a *Authority) sendSummaryChunk(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	base, req seam.DispatchRequest, view, previous, source string, offset, chunk int, budget *contextSummaryBudget,
	consumed *int, estimate *int64, attempts *[]seam.OpaqueID, retain retainContextSummaryRetry) (string, seam.OpaqueID, error) {
	var decision summaryCut
	defer decision.settle(false)
	for {
		text, id, err := a.summarizeContextChunk(decision.context(ctx), job, adapter, req)
		if id != "" {
			*attempts = append(*attempts, id)
		}
		over, ok := seam.ContextOverflowOf(nil, err)
		if !ok || budget.Cuts >= maxSummaryCuts || ctx.Err() != nil {
			return text, id, err
		}
		budget.recalibrate(*estimate, req.MaxTokens, over)
		base.ContextSummaryRetry = req.ContextSummaryRetry
		limit := budget.inputLimit(req.MaxTokens)
		next, used, fitted, fitErr := a.retryChunk(job, chunk, base, view, previous, source, offset,
			limit, req.MaxTokens, req.ContextPreparationInstructions)
		if fitErr != nil || used <= 0 || used >= *consumed || fitted > limit {
			a.log.Warn("message: smaller context summary request cannot be fitted", "module", "message",
				"operation_id", job.op.operationID, "chunk", chunk,
				"cause", "summary_request_too_long", "fit_error", fitErr, "source_bytes", *consumed, "fitted_bytes", used)
			return "", id, err
		}
		budget.Cuts++
		a.log.Info("message: context summary request cut", "module", "message", "receipt", true,
			"operation_id", job.op.operationID, "chunk", chunk, "cut", budget.Cuts,
			"source_view", view, "source_bytes_before", *consumed, "source_bytes_after", used, "estimated_input_tokens", *estimate,
			"requested_tokens", overflowCount(over.RequestedTokens), "limit_tokens", overflowCount(over.LimitTokens),
			"estimate_per_provider_token", budget.Scale)
		if retain != nil {
			if e := retain(next, used, *attempts); e != nil {
				return "", id, e
			}
		}
		decision.settle(true)
		req, *consumed, *estimate = next, used, fitted
	}
}
