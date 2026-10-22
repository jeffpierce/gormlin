package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) summarizeContextSource(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	base seam.DispatchRequest, plan contextplan.Plan, parent *seam.ContextCheckpoint, window, outputTokens, before int64,
	observed *seam.UsageModelWindow, initialAttempts []seam.OpaqueID, manual bool) (string, []seam.OpaqueID, error) {
	var summary string
	attempts := append([]seam.OpaqueID(nil), initialAttempts...)
	for index, remaining := 0, plan.Source; remaining != ""; index++ {
		if err := ctx.Err(); err != nil {
			return "", attempts, err
		}
		request, consumed, estimated, err := nextContextSummaryChunk(base, summary, remaining, window, outputTokens)
		if err != nil {
			return "", attempts, err
		}
		if err = retainPolicySummaryCursor(job, plan, parent, request, remaining, summary, consumed, index,
			window, outputTokens, before, observed, attempts, manual); err != nil {
			return "", attempts, err
		}
		retainRetry := func(retryRequest seam.DispatchRequest, retryConsumed int, retryAttempts []seam.OpaqueID) error {
			return retainPolicySummaryCursor(job, plan, parent, retryRequest, remaining, summary, retryConsumed, index,
				window, outputTokens, before, observed, retryAttempts, manual)
		}
		candidate, used, lastEstimate, chunkAttempts, summaryErr := a.summarizeContextChunkWithRetry(ctx, job, adapter,
			base, request, summary, remaining, window, outputTokens, consumed, estimated, false, attempts, retainRetry, index+1)
		attempts = append(attempts, chunkAttempts...)
		if summaryErr != nil {
			var attempt seam.OpaqueID
			if len(chunkAttempts) > 0 {
				attempt = chunkAttempts[len(chunkAttempts)-1]
			}
			job.noteSummaryRejected(summaryErr, lastEstimate, attempt)
			return "", attempts, summaryErr
		}
		summary = candidate
		remaining = remaining[used:]
	}
	return summary, attempts, nil
}
