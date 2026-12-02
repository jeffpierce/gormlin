package message

import (
	"context"
	"errors"
	"strings"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// retryChunk fits the smaller retry chunk starting at offset of the whole
// summary source. A v2 view uses the attributed chunker (row/block attribution
// repeated before each fragment, at any offset); legacy views, and a v2 source
// that is not whole canonical JSON, use the plain chunker over source[offset:].
// A non-empty instruction (the compact brief) replaces the standard one after
// fitting, its size difference reserved from limit.
func (a *Authority) retryChunk(job *dispatchJob, chunk int, base seam.DispatchRequest, view, previous, source string, offset int,
	limit, outputTokens int64, instruction string) (seam.DispatchRequest, int, int64, error) {
	var delta int64
	if instruction != "" {
		std := contextSummaryRequest(base, view, previous, "", outputTokens)
		alt := std
		alt.ContextPreparationInstructions = instruction
		delta = contextplan.Estimate(alt) - contextplan.Estimate(std)
	}
	var req seam.DispatchRequest
	var used int
	var estimate int64
	var err error
	plain := view != contextplan.SourceViewAttributed
	if !plain {
		req, used, estimate, err = nextAttributedSummaryChunk(base, previous, source, offset, limit-delta, outputTokens)
		if err != nil && !errors.Is(err, errContextSummaryNoSpace) && !errors.Is(err, errContextSummaryFraming) {
			a.log.Warn("message: attributed retry chunk unavailable; cutting without repeated attribution", "module", "message",
				"operation_id", job.op.operationID, "decision", "plain_retry_chunk", "cause", err.Error(), "chunk", chunk,
				"source_offset", offset, "source_bytes", len(source)-offset)
			plain = true
		}
	}
	if plain {
		req, used, estimate, err = nextContextSummaryChunkWithin(base, view, previous, source[offset:], limit-delta, outputTokens)
	}
	if err == nil && instruction != "" {
		req.ContextPreparationInstructions = instruction
		estimate = contextplan.Estimate(req)
	}
	return req, used, estimate, err
}

func compactFallbackDecision(view string) string {
	if contextplan.LegacySourceView(view) {
		return "fail"
	}
	return "compact_fallback"
}

// compactSummaryResult retains the instruction the compact request carried
// alongside the produced brief, so every receipt after it can name it.
type compactSummaryResult struct {
	text, instruction string
	consumed          int
	estimate          int64
	attempts          []seam.OpaqueID
	err               error
	fitErr            error // why the compact request itself could not be framed, when it could not
}

// compactSummaryFallback returns, like summarizeContextChunkWithRetry, the
// instruction of the request whose response was accepted ("" on failure).
// It is the after-output-cap path: the compact request follows a request that was
// sent and capped, so it is that chunk's retry.
func (a *Authority) compactSummaryFallback(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	base seam.DispatchRequest, view, previous, source string, offset int, budget contextSummaryBudget, initialTokens int64,
	consumed int, estimate int64, attempts []seam.OpaqueID, prior int, retain retainContextSummaryRetry, chunk int, original error,
) (string, int, int64, []seam.OpaqueID, string, error) {
	result := a.compactSummaryFallbackResult(ctx, job, adapter, base, view, previous, source, offset, budget, initialTokens, consumed, estimate, attempts, prior, retain, chunk, true, original)
	return result.text, result.consumed, result.estimate, result.attempts, result.instruction, result.err
}

// compactSummaryFallbackResult sends the compact request for the chunk at offset.
// afterCap says whether a request for this chunk was already sent and capped: the
// compact request is then its retry. When the full prompt could not even be framed
// (afterCap false) nothing was sent for the chunk, so the compact request is its
// first attempt and is retained as one: no RetryPending, so no completed attempt
// is required to resume it.
func (a *Authority) compactSummaryFallbackResult(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	base seam.DispatchRequest, view, previous, source string, offset int, budget contextSummaryBudget, initialTokens int64,
	consumed int, estimate int64, attempts []seam.OpaqueID, prior int, retain retainContextSummaryRetry, chunk int, afterCap bool, original error,
) compactSummaryResult {
	if contextplan.LegacySourceView(view) {
		return compactSummaryResult{consumed: consumed, estimate: estimate, attempts: attempts[prior:], err: original}
	}
	reserve := max(int64(1), initialTokens/2)
	a.log.Info("compaction brief compact fallback", "module", "message", "cause", contextSummaryFailureReason(original),
		"window", budget.ProviderWindow, "reserve", reserve, "instruction_version", contextbrief.CompactVersion, "operation_id", job.op.operationID,
		"chunk", chunk, "source_offset", offset, "after_output_cap", afterCap)
	base.ContextSummaryRetry = afterCap
	limit := budget.inputLimit(reserve)
	req, best, fitted, fitErr := a.retryChunk(job, chunk, base, view, previous, source, offset, limit, reserve, contextbrief.CompactSummaryInstruction)
	if fitErr != nil {
		a.log.Info("message: compaction brief compact request cannot be framed", "module", "message", "receipt", true,
			"operation_id", job.op.operationID, "decision", "fail_compact_fallback", "cause", contextSummaryFailureReason(fitErr),
			"chunk", chunk, "source_offset", offset, "compact_framing_error", fitErr.Error(), "original_cause", original.Error())
		return compactSummaryResult{consumed: consumed, estimate: estimate, attempts: attempts[prior:], err: original, fitErr: fitErr}
	}
	estimate = fitted
	if retain != nil {
		if err := retain(req, best, attempts); err != nil {
			return compactSummaryResult{consumed: consumed, estimate: estimate, attempts: attempts[prior:], err: err}
		}
	}
	a.logContextSummaryRequest(job, req, budget, chunk, best, estimate, "retry_summary", "compact_fallback", len(previous))
	text, id, err := a.summarizeContextChunk(ctx, job, adapter, req)
	if id != "" {
		attempts = append(attempts, id)
	}
	if err != nil || strings.TrimSpace(text) == "" {
		cause := "summary_unusable"
		if err != nil {
			cause = err.Error()
		}
		a.logContextSummaryFailure(job, chunk, contextSummaryFailureReason(original), "compact_failure", cause)
		return compactSummaryResult{consumed: best, estimate: estimate, attempts: attempts[prior:], err: original}
	}
	result := compactSummaryResult{text: text, instruction: req.ContextPreparationInstructions}
	a.log.Info("message: context summary retry completed", append([]any{"module", "message", "receipt", true,
		"operation_id", job.op.operationID, "decision", "accept_retry_summary", "cause", "complete_response", "chunk", chunk,
		"attempt_id", id, "source_bytes", best, "chunk_bytes", best, "summary_bytes", len(result.text), "output_reserve_tokens", reserve},
		checkBrief(result.text, sentSummaryFormat(view, result.instruction)).attrs()...)...)
	result.consumed, result.estimate, result.attempts = best, estimate, attempts[prior:]
	return result
}
