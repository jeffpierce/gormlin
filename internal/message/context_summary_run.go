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
	observed *seam.UsageModelWindow, initialAttempts []seam.OpaqueID, manual bool) (string, string, []seam.OpaqueID, error) {
	var summary, instruction string // instruction: the last accepted chunk's, which the final brief was written under
	attempts := append([]seam.OpaqueID(nil), initialAttempts...)
	for index, remaining := 0, plan.Source; remaining != ""; index++ {
		if err := ctx.Err(); err != nil {
			return "", "", attempts, err
		}
		request, consumed, estimated, err := nextSummarySourceChunk(base, plan.SourceView, summary, plan.Source, remaining, budget.inputLimit(outputTokens), outputTokens)
		if err != nil {
			return "", "", attempts, err
		}
		if err = retainPolicySummaryCursor(job, plan, parent, request, remaining, summary, consumed, index,
			budget, outputTokens, before, observed, attempts, manual); err != nil {
			return "", "", attempts, err
		}
		chunkStarted, total := time.Now(), index+estimatedChunks(len(remaining), consumed)
		job.summaryCard.phase(fmt.Sprintf("summarizing chunk %d of about %d (%s of history)", index+1, total, approxBytes(consumed)))
		retainRetry := func(retryRequest seam.DispatchRequest, retryConsumed int, retryAttempts []seam.OpaqueID) error {
			return retainPolicySummaryCursor(job, plan, parent, retryRequest, remaining, summary, retryConsumed, index,
				budget, outputTokens, before, observed, retryAttempts, manual)
		}
		candidate, used, lastEstimate, chunkAttempts, sent, summaryErr := a.summarizeContextChunkWithRetry(ctx, job, adapter,
			base, request, plan.SourceView, summary, plan.Source, len(plan.Source)-len(remaining), budget, outputTokens, consumed, estimated, false, attempts, retainRetry, index+1)
		attempts = append(attempts, chunkAttempts...)
		a.logContextSummaryChunk(job, index+1, total, consumed, used, len(candidate), chunkStarted, sentSummaryFormat(plan.SourceView, sent).version, summaryErr)
		if summaryErr != nil {
			var attempt seam.OpaqueID
			if len(chunkAttempts) > 0 {
				attempt = chunkAttempts[len(chunkAttempts)-1]
			}
			job.noteSummaryRejected(summaryErr, lastEstimate, attempt)
			return "", "", attempts, summaryErr
		}
		a.noteSummaryCarry(job, plan.SourceView, sent, index+1, carriedBrief(base, summary), candidate)
		summary, instruction = candidate, sent
		remaining = remaining[used:]
	}
	return summary, instruction, attempts, nil
}

// nextSummarySourceChunk prepares one chunk of remaining, the unconsumed tail
// of source. An attributed-source-v2 view is cut by the attributed chunker,
// which repeats author and time where a cut lands inside a block; the legacy
// views keep the plain byte chunker their saved offsets were measured with.
func nextSummarySourceChunk(base seam.DispatchRequest, view, previous, source, remaining string, limit, outputTokens int64) (seam.DispatchRequest, int, int64, error) {
	if contextplan.LegacySourceView(view) {
		return nextContextSummaryChunkWithin(base, view, previous, remaining, limit, outputTokens)
	}
	return nextAttributedSummaryChunk(base, previous, source, len(source)-len(remaining), limit, outputTokens)
}

// noteSummaryCarry runs the brief carry check under the instruction of the
// request whose brief was accepted (the compact fallback's, after one), not the
// one its view would default to. Text that is none of the known prompts is not
// checked, and says so: it must not be called brief-v1.
func (a *Authority) noteSummaryCarry(job *dispatchJob, view, instruction string, chunk int, previous, next string) {
	format, ok := summaryFormatForInstruction(instruction)
	if !ok {
		a.log.Warn("message: compaction brief carry not checked", "module", "message", "operation_id", job.op.operationID,
			"chunk", chunk, "source_view", view, "cause", "summary instruction is not a known version", "decision", "skip_carry_check")
		return
	}
	a.noteBriefCarry(job, format, chunk, previous, next)
}

// logContextSummaryChunk is the INFO receipt of one summary request: which
// chunk of how many (an estimate until the last), how much history it covered,
// the summary it produced and how long it took.
func (a *Authority) logContextSummaryChunk(job *dispatchJob, chunk, estimatedTotal, requestedBytes, consumedBytes, summaryBytes int,
	started time.Time, instructionVersion string, err error) {
	outcome, cause := "ok", ""
	if err != nil {
		outcome, cause, instructionVersion = "failed", err.Error(), ""
	}
	a.log.Info("message: context summary chunk", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, seam.LogKeyTraceID, job.op.traceID, "conversation_id", job.cmd.ConversationID,
		"chunk", chunk, "estimated_chunks", estimatedTotal, "requested_source_bytes", requestedBytes,
		"consumed_source_bytes", consumedBytes, "summary_bytes", summaryBytes, "instruction_version", instructionVersion, "outcome", outcome, "cause", cause,
		"duration_ms", time.Since(started).Milliseconds())
}
