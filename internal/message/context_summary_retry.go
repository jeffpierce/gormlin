package message

import (
	"context"
	"errors"
	"strings"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	contextSummaryMinimumOutputTokens = int64(2048)
	contextSummaryPreferredOutputCap  = int64(32768)
	contextSummaryRetryOutputCap      = int64(65536)
)

var (
	errContextSummaryOutputCapped   = errors.New("context summary response reached its output cap")
	errContextSummaryRetryExhausted = errors.New("context summary retry also reached its output cap")
	errContextSummaryRetryNoSpace   = errors.New("context summary window cannot fit a larger retry reserve and source")
	errContextSummaryTooShort       = errors.New("context summary fell below its minimum size relative to the source")
	errContextSummaryToolUse        = errors.New("context summary requested a tool; no tool was executed")
	errContextSummaryUnusable       = errors.New("context summary produced no usable bounded summary")
)

func contextSummaryOutputReserve(window int64) (int64, error) {
	if window <= contextSummaryMinimumOutputTokens {
		return 0, errContextWindowTooSmall
	}
	return min(max(contextSummaryMinimumOutputTokens, window/4), contextSummaryPreferredOutputCap), nil
}

func largerContextSummaryOutputReserve(window, current int64) (int64, error) {
	if window <= 1 || current <= 0 {
		return 0, errContextSummaryRetryNoSpace
	}
	next := max(current+1024, current*2)
	limit := min(contextSummaryRetryOutputCap, window-1)
	if next > limit {
		next = limit
	}
	if next <= current {
		return 0, errContextSummaryRetryNoSpace
	}
	return next, nil
}

type retainContextSummaryRetry func(request seam.DispatchRequest, consumed int, attempts []seam.OpaqueID) error

func (a *Authority) summarizeContextChunkWithRetry(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	base, firstRequest seam.DispatchRequest, view, previous, remaining string, budget contextSummaryBudget, initialOutputTokens int64,
	firstConsumed int, firstEstimate int64, retryAlreadyUsed bool, priorAttempts []seam.OpaqueID,
	retain retainContextSummaryRetry, chunk int) (string, int, int64, []seam.OpaqueID, error) {
	a.logContextSummaryRequest(job, firstRequest, budget, chunk, firstConsumed, firstEstimate, "dispatch_summary",
		"initial_chunk", len(previous))
	candidate, id, err := a.summarizeContextChunk(ctx, job, adapter, firstRequest)
	attempts := append([]seam.OpaqueID(nil), priorAttempts...)
	if id != "" {
		attempts = append(attempts, id)
	}
	if !errors.Is(err, errContextSummaryOutputCapped) {
		if err != nil {
			a.logContextSummaryFailure(job, chunk, contextSummaryFailureReason(err))
			return "", firstConsumed, firstEstimate, attempts[len(priorAttempts):], err
		}
		if strings.TrimSpace(candidate) == "" {
			a.logContextSummaryFailure(job, chunk, "summary_unusable", "source_bytes", firstConsumed, "summary_bytes", len(candidate))
			return "", firstConsumed, firstEstimate, attempts[len(priorAttempts):], errContextSummaryUnusable
		}
		a.log.Info("message: context summary chunk completed", append([]any{"module", "message", "receipt", true,
			"operation_id", job.op.operationID, "decision", "accept_summary_chunk", "cause", "complete_response",
			"chunk", chunk, "attempt_id", id, "source_bytes", firstConsumed, "chunk_bytes", firstConsumed,
			"summary_bytes", len(candidate), "output_reserve_tokens", firstRequest.MaxTokens},
			checkBrief(candidate, summaryFormatFor(view)).attrs()...)...)
		return candidate, firstConsumed, firstEstimate, attempts[len(priorAttempts):], nil
	}
	if retryAlreadyUsed {
		a.logContextSummaryCap(job, chunk, id, 2, firstRequest.MaxTokens, compactFallbackDecision(view), "output_cap_exhausted")
		return a.compactSummaryFallback(ctx, job, adapter, base, view, previous, remaining, budget, initialOutputTokens, firstConsumed, firstEstimate, attempts, len(priorAttempts), retain, chunk, errContextSummaryRetryExhausted)
	}
	retryTokens, reserveErr := largerContextSummaryOutputReserve(budget.ProviderWindow, initialOutputTokens)
	if reserveErr != nil {
		a.logContextSummaryCap(job, chunk, id, 1, firstRequest.MaxTokens, compactFallbackDecision(view), "retry_window_too_small")
		return a.compactSummaryFallback(ctx, job, adapter, base, view, previous, remaining, budget, initialOutputTokens, firstConsumed, firstEstimate, attempts, len(priorAttempts), retain, chunk, errContextSummaryRetryNoSpace)
	}
	a.logContextSummaryCap(job, chunk, id, 1, firstRequest.MaxTokens, "retry", "provider_reached_output_cap",
		"retry_output_reserve_tokens", retryTokens)
	retryBase := base
	retryBase.ContextSummaryRetry = true
	retryRequest, retryConsumed, retryEstimate, fitErr := a.retryChunk(job, chunk, retryBase, view, previous, remaining, budget.inputLimit(retryTokens), retryTokens, "")
	if fitErr != nil {
		if contextplan.LegacySourceView(view) {
			a.logContextSummaryFailure(job, chunk, "retry_window_too_small", "retry_output_reserve_tokens", retryTokens)
		}
		return a.compactSummaryFallback(ctx, job, adapter, base, view, previous, remaining, budget, initialOutputTokens, firstConsumed, retryEstimate, attempts, len(priorAttempts), retain, chunk, errContextSummaryRetryNoSpace)
	}
	if retain != nil {
		if err = retain(retryRequest, retryConsumed, attempts); err != nil {
			return "", firstConsumed, retryEstimate, attempts[len(priorAttempts):], err
		}
	}
	a.logContextSummaryRequest(job, retryRequest, budget, chunk, retryConsumed, retryEstimate,
		"retry_summary", "retry_after_output_cap", len(previous))
	retrySummary, retryID, retryErr := a.summarizeContextChunk(ctx, job, adapter, retryRequest)
	if retryID != "" {
		attempts = append(attempts, retryID)
	}
	if errors.Is(retryErr, errContextSummaryOutputCapped) {
		a.logContextSummaryCap(job, chunk, retryID, 2, retryRequest.MaxTokens, compactFallbackDecision(view), "output_cap_exhausted")
		return a.compactSummaryFallback(ctx, job, adapter, base, view, previous, remaining, budget, initialOutputTokens, retryConsumed, retryEstimate, attempts, len(priorAttempts), retain, chunk, errContextSummaryRetryExhausted)
	}
	if retryErr != nil {
		a.logContextSummaryFailure(job, chunk, contextSummaryFailureReason(retryErr))
		return "", retryConsumed, retryEstimate, attempts[len(priorAttempts):], retryErr
	}
	if strings.TrimSpace(retrySummary) == "" {
		a.logContextSummaryFailure(job, chunk, "summary_unusable", "source_bytes", retryConsumed, "summary_bytes", len(retrySummary))
		return "", retryConsumed, retryEstimate, attempts[len(priorAttempts):], errContextSummaryUnusable
	}
	a.log.Info("message: context summary retry completed", append([]any{"module", "message", "receipt", true,
		"operation_id", job.op.operationID, "decision", "accept_retry_summary", "cause", "complete_response",
		"chunk", chunk, "attempt_id", retryID, "source_bytes", retryConsumed, "chunk_bytes", retryConsumed,
		"summary_bytes", len(retrySummary), "output_reserve_tokens", retryTokens},
		checkBrief(retrySummary, summaryFormatFor(view)).attrs()...)...)
	return retrySummary, retryConsumed, retryEstimate, attempts[len(priorAttempts):], nil
}

// retryChunk fits the smaller retry chunk. A v2 view uses the attributed chunker
// (row/block attribution repeated before each fragment); legacy views, and a v2
// remaining that is not a whole canonical source (the suffix left after earlier
// chunks), use the plain chunker. A non-empty instruction (the compact brief)
// replaces the standard one after fitting, its size difference reserved from limit.
func (a *Authority) retryChunk(job *dispatchJob, chunk int, base seam.DispatchRequest, view, previous, remaining string,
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
		req, used, estimate, err = nextAttributedSummaryChunk(base, previous, remaining, 0, limit-delta, outputTokens)
		if err != nil && !errors.Is(err, errContextSummaryNoSpace) && !errors.Is(err, errContextSummaryFraming) {
			a.log.Warn("message: attributed retry chunk unavailable; cutting without repeated attribution", "module", "message",
				"operation_id", job.op.operationID, "decision", "plain_retry_chunk", "cause", err.Error(), "chunk", chunk, "source_bytes", len(remaining))
			plain = true
		}
	}
	if plain {
		req, used, estimate, err = nextContextSummaryChunkWithin(base, view, previous, remaining, limit-delta, outputTokens)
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

// compactSummaryResult retains the instruction identity alongside the produced brief
// for downstream receipt wiring.
type compactSummaryResult struct {
	text, instructionVersion string
	consumed                 int
	estimate                 int64
	attempts                 []seam.OpaqueID
	err                      error
}

func (a *Authority) compactSummaryFallback(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	base seam.DispatchRequest, view, previous, remaining string, budget contextSummaryBudget, initialTokens int64,
	consumed int, estimate int64, attempts []seam.OpaqueID, prior int, retain retainContextSummaryRetry, chunk int, original error,
) (string, int, int64, []seam.OpaqueID, error) {
	result := a.compactSummaryFallbackResult(ctx, job, adapter, base, view, previous, remaining, budget, initialTokens, consumed, estimate, attempts, prior, retain, chunk, original)
	return result.text, result.consumed, result.estimate, result.attempts, result.err
}

func (a *Authority) compactSummaryFallbackResult(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	base seam.DispatchRequest, view, previous, remaining string, budget contextSummaryBudget, initialTokens int64,
	consumed int, estimate int64, attempts []seam.OpaqueID, prior int, retain retainContextSummaryRetry, chunk int, original error,
) compactSummaryResult {
	if contextplan.LegacySourceView(view) {
		return compactSummaryResult{consumed: consumed, estimate: estimate, attempts: attempts[prior:], err: original}
	}
	reserve := max(int64(1), initialTokens/2)
	a.log.Info("compaction brief compact fallback", "module", "message", "cause", contextSummaryFailureReason(original),
		"window", budget.ProviderWindow, "reserve", reserve, "instruction_version", contextbrief.CompactVersion, "operation_id", job.op.operationID)
	base.ContextSummaryRetry = true
	limit := budget.inputLimit(reserve)
	req, best, fitted, fitErr := a.retryChunk(job, chunk, base, view, previous, remaining, limit, reserve, contextbrief.CompactSummaryInstruction)
	if fitErr != nil {
		return compactSummaryResult{consumed: consumed, estimate: estimate, attempts: attempts[prior:], err: original}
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
	result := compactSummaryResult{text: text, instructionVersion: contextbrief.CompactVersion}
	format := summaryFormat{version: result.instructionVersion, instruction: contextbrief.CompactSummaryInstruction, sha256: contextbrief.Digest(contextbrief.CompactSummaryInstruction)}
	a.log.Info("message: context summary retry completed", append([]any{"module", "message", "receipt", true,
		"operation_id", job.op.operationID, "decision", "accept_retry_summary", "cause", "complete_response", "chunk", chunk,
		"attempt_id", id, "source_bytes", best, "chunk_bytes", best, "summary_bytes", len(result.text), "output_reserve_tokens", reserve},
		checkBrief(result.text, format).attrs()...)...)
	result.consumed, result.estimate, result.attempts = best, estimate, attempts[prior:]
	return result
}

func (a *Authority) logContextSummaryRequest(job *dispatchJob, request seam.DispatchRequest, budget contextSummaryBudget,
	chunk, sourceBytes int, estimated int64, decision, cause string, previousBytes int) {
	a.log.Info("message: context summary request prepared", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, "decision", decision, "cause", cause,
		"chunk", chunk, "source_bytes", sourceBytes, "previous_summary_bytes", previousBytes,
		"estimated_input_tokens", estimated, "input_budget_estimate_tokens", budget.inputLimit(request.MaxTokens),
		"summary_window_bound_tokens", budget.ProviderWindow, "recovery_bound", budget.RecoveryBound,
		"estimate_per_provider_token", budget.Scale,
		"output_reserve_tokens", request.MaxTokens, "thinking_off_retry", request.ContextSummaryRetry)
}

func (a *Authority) logContextSummaryCap(job *dispatchJob, chunk int, attemptID seam.OpaqueID, attempt int,
	reserve int64, decision, cause string, extra ...any) {
	attrs := []any{"module", "message", "receipt", true, "operation_id", job.op.operationID,
		"decision", decision, "cause", cause, "chunk", chunk, "attempt", attempt,
		"attempt_id", attemptID, "response_stop_reason", seam.StopReasonMaxTokens,
		"output_reserve_tokens", reserve, "output_accepted", false}
	attrs = append(attrs, extra...)
	a.log.Info("message: context summary output capped", attrs...)
}

func (a *Authority) logContextSummaryFailure(job *dispatchJob, chunk int, reason string, extra ...any) {
	attrs := []any{"module", "message", "receipt", true, "operation_id", job.op.operationID,
		"decision", "fail_compaction", "cause", reason, "chunk", chunk}
	attrs = append(attrs, extra...)
	a.log.Info("message: context summary failed", attrs...)
}

func contextSummaryFailureReason(err error) string {
	var refusal *provider.RequestRefusal
	if errors.As(err, &refusal) && refusal.Reason == "context_summary_thinking_control_unavailable" {
		return "thinking_control_unavailable"
	}
	switch {
	case errors.Is(err, errContextSummaryRetryExhausted):
		return "output_cap_exhausted"
	case errors.Is(err, errContextSummaryRetryNoSpace):
		return "retry_window_too_small"
	case errors.Is(err, errContextSummaryTooShort):
		return "summary_below_floor"
	case errors.Is(err, errContextSummaryUnusable), errors.Is(err, errContextSummaryToolUse):
		return "summary_unusable"
	case errors.Is(err, errContextWindowTooSmall), errors.Is(err, errContextSummaryNoSpace), errors.Is(err, errContextSummaryFraming):
		return "window_too_small"
	case errors.Is(err, errContextNotReduced):
		return "context_not_reduced"
	case errors.Is(err, errContextStillTooLarge):
		return "context_still_too_large"
	default:
		return "provider_failed"
	}
}
