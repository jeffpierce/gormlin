package message

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) summarizeContextSource(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	base seam.DispatchRequest, plan contextplan.Plan, parent *seam.ContextCheckpoint, budget contextSummaryBudget, outputTokens, before int64,
	observed *seam.UsageModelWindow, initialAttempts []seam.OpaqueID, manual bool) (string, []seam.OpaqueID, error) {
	var summary string
	attempts := append([]seam.OpaqueID(nil), initialAttempts...)
	for index, remaining := 0, plan.Source; remaining != ""; index++ {
		if err := ctx.Err(); err != nil {
			return "", attempts, err
		}
		request, consumed, estimated, err := nextContextSummaryChunkWithin(base, plan.SourceView, summary, remaining, budget.inputLimit(outputTokens), outputTokens)
		if err != nil {
			return "", attempts, err
		}
		if err = retainPolicySummaryCursor(job, plan, parent, request, remaining, summary, consumed, index,
			budget, outputTokens, before, observed, attempts, manual); err != nil {
			return "", attempts, err
		}
		chunkStarted, total := time.Now(), index+estimatedChunks(len(remaining), consumed)
		job.summaryCard.phase(fmt.Sprintf("summarizing chunk %d of about %d (%s of history)", index+1, total, approxBytes(consumed)))
		retainRetry := func(retryRequest seam.DispatchRequest, retryConsumed int, retryAttempts []seam.OpaqueID) error {
			return retainPolicySummaryCursor(job, plan, parent, retryRequest, remaining, summary, retryConsumed, index,
				budget, outputTokens, before, observed, retryAttempts, manual)
		}
		candidate, used, lastEstimate, chunkAttempts, summaryErr := a.summarizeContextChunkWithRetry(ctx, job, adapter,
			base, request, plan.SourceView, summary, remaining, budget, outputTokens, consumed, estimated, false, attempts, retainRetry, index+1)
		attempts = append(attempts, chunkAttempts...)
		a.logContextSummaryChunk(job, index+1, total, consumed, used, len(candidate), chunkStarted, summaryErr)
		if summaryErr != nil {
			var attempt seam.OpaqueID
			if len(chunkAttempts) > 0 {
				attempt = chunkAttempts[len(chunkAttempts)-1]
			}
			job.noteSummaryRejected(summaryErr, lastEstimate, attempt)
			return "", attempts, summaryErr
		}
		a.noteBriefCarry(job, summaryFormatFor(plan.SourceView), index+1, carriedBrief(base, summary), candidate)
		summary = candidate
		remaining = remaining[used:]
	}
	return summary, attempts, nil
}

// logContextSummaryChunk is the INFO receipt of one summary request: which
// chunk of how many (an estimate until the last), how much history it covered,
// the summary it produced and how long it took.
func (a *Authority) logContextSummaryChunk(job *dispatchJob, chunk, estimatedTotal, requestedBytes, consumedBytes, summaryBytes int,
	started time.Time, err error) {
	outcome, cause := "ok", ""
	if err != nil {
		outcome, cause = "failed", err.Error()
	}
	a.log.Info("message: context summary chunk", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, seam.LogKeyTraceID, job.op.traceID, "conversation_id", job.cmd.ConversationID,
		"chunk", chunk, "estimated_chunks", estimatedTotal, "requested_source_bytes", requestedBytes,
		"consumed_source_bytes", consumedBytes, "summary_bytes", summaryBytes, "outcome", outcome, "cause", cause,
		"duration_ms", time.Since(started).Milliseconds())
}
