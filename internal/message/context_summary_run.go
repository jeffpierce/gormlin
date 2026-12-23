package message

import (
	"context"
	"errors"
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
		budget.Cuts = 0
		offset := len(plan.Source) - len(remaining)
		request, consumed, estimated, err := nextSummarySourceChunk(base, plan.SourceView, summary, plan.Source, remaining, budget.inputLimit(outputTokens), outputTokens)
		if err != nil && !cannotFrameSummaryChunk(plan.SourceView, err) {
			return "", "", attempts, err
		}
		retainRetry := func(retryRequest seam.DispatchRequest, retryConsumed int, retryAttempts []seam.OpaqueID) error {
			return retainPolicySummaryCursor(job, plan, parent, retryRequest, remaining, summary, retryConsumed, index,
				budget, outputTokens, before, observed, retryAttempts, manual)
		}
		chunkStarted := time.Now()
		var (
			candidate     string
			used          int
			lastEstimate  int64
			chunkAttempts []seam.OpaqueID
			sent          string
			summaryErr    error
		)
		if err != nil {
			// The full instruction leaves no room for source in this window: try the compact one.
			job.summaryCard.phase(fmt.Sprintf("summarizing chunk %d with the compact brief (full instruction does not fit the window)", index+1))
			candidate, used, lastEstimate, chunkAttempts, sent, summaryErr = a.summarizeUnframedChunk(ctx, job, adapter,
				base, plan, summary, &budget, outputTokens, attempts, offset, index+1, retainRetry, err)
			consumed = used
		} else {
			if err = retainPolicySummaryCursor(job, plan, parent, request, remaining, summary, consumed, index,
				budget, outputTokens, before, observed, attempts, manual); err != nil {
				return "", "", attempts, err
			}
			job.summaryCard.phase(fmt.Sprintf("summarizing chunk %d of about %d (%s of history)", index+1, index+estimatedChunks(len(remaining), consumed), approxBytes(consumed)))
			candidate, used, lastEstimate, chunkAttempts, sent, summaryErr = a.summarizeContextChunkWithRetry(ctx, job, adapter,
				base, request, plan.SourceView, summary, plan.Source, offset, &budget, outputTokens, consumed, estimated, false, attempts, retainRetry, index+1)
		}
		total := index + estimatedChunks(len(remaining), consumed)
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

// contextSummaryFramingFailure is the typed failure of a chunk that neither the
// full nor the compact summary instruction can frame inside the window. It
// unwraps to the full instruction's own framing error, the real cause, and
// names the compact request's own fit error when it could not be framed.
type contextSummaryFramingFailure struct {
	Chunk, SourceOffset int
	CompactRequestSent  bool // the compact request was sent and its response was not usable
	Cause               error
	CompactCause        error // why the compact request could not be framed (nil when it was sent)
}

func (e *contextSummaryFramingFailure) Error() string {
	compact := "compact instruction does not fit the window either"
	if e.CompactCause != nil {
		compact += " (" + e.CompactCause.Error() + ")"
	}
	if e.CompactRequestSent {
		compact = "compact instruction was sent and failed"
	}
	return fmt.Sprintf("context summary chunk %d at source offset %d: full instruction cannot frame it (%v); %s", e.Chunk, e.SourceOffset, e.Cause, compact)
}

func (e *contextSummaryFramingFailure) Unwrap() error { return e.Cause }

// cannotFrameSummaryChunk reports whether err means the full instruction left
// no room for source. Only a view with a compact fallback can try another
// instruction; a legacy view keeps its original failure.
func cannotFrameSummaryChunk(view string, err error) bool {
	return !contextplan.LegacySourceView(view) && (errors.Is(err, errContextSummaryFraming) || errors.Is(err, errContextSummaryNoSpace))
}

// summarizeUnframedChunk runs the chunk at offset of plan.Source under the
// compact instruction, after the full one could not be framed (fullErr). It
// returns summarizeContextChunkWithRetry's tuple; on failure the error is a
// *contextSummaryFramingFailure, and no provider request was sent unless
// CompactRequestSent says so.
func (a *Authority) summarizeUnframedChunk(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	base seam.DispatchRequest, plan contextplan.Plan, previous string, budget *contextSummaryBudget, outputTokens int64,
	attempts []seam.OpaqueID, offset, chunk int, retain retainContextSummaryRetry, fullErr error) (string, int, int64, []seam.OpaqueID, string, error) {
	a.log.Info("message: compaction brief full instruction cannot frame chunk", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, "decision", "compact_fallback", "cause", "framing", "chunk", chunk,
		"source_offset", offset, "window", budget.ProviderWindow, "previous_summary_bytes", len(previous), "framing_error", fullErr.Error())
	r := a.compactSummaryFallbackResult(ctx, job, adapter, base, plan.SourceView, previous, plan.Source, offset, budget, outputTokens,
		0, 0, attempts, len(attempts), retain, chunk, false, fullErr)
	if r.err == nil {
		return r.text, r.consumed, r.estimate, r.attempts, r.instruction, nil
	}
	if r.err != fullErr { // the cursor could not be retained: that failure stands as it is
		return "", r.consumed, r.estimate, r.attempts, "", r.err
	}
	sent := len(r.attempts) > 0
	if !sent {
		compactCause := ""
		if r.fitErr != nil {
			compactCause = r.fitErr.Error()
		}
		a.logContextSummaryFailure(job, chunk, contextSummaryFailureReason(fullErr), "source_offset", offset, "compact_request_sent", false,
			"framing_error", fullErr.Error(), "compact_framing_error", compactCause)
	}
	return "", r.consumed, r.estimate, r.attempts, "", &contextSummaryFramingFailure{Chunk: chunk, SourceOffset: offset, CompactRequestSent: sent,
		Cause: fullErr, CompactCause: r.fitErr}
}
