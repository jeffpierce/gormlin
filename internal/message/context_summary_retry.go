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

// summarizeContextChunkWithRetry sends firstRequest, the chunk at offset of the
// whole summary source, and on an output cap re-cuts from that offset (smaller
// retry, then the compact brief), so a v2 fragment keeps its author and time at
// any offset. It returns the instruction of the request whose response was
// accepted ("" on failure): a compact fallback is brief-v1-compact downstream.
func (a *Authority) summarizeContextChunkWithRetry(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	base, firstRequest seam.DispatchRequest, view, previous, source string, offset int, budget *contextSummaryBudget, initialOutputTokens int64,
	firstConsumed int, firstEstimate int64, retryAlreadyUsed bool, priorAttempts []seam.OpaqueID,
	retain retainContextSummaryRetry, chunk int) (string, int, int64, []seam.OpaqueID, string, error) {
	a.logContextSummaryRequest(job, firstRequest, *budget, chunk, firstConsumed, firstEstimate, "dispatch_summary",
		"initial_chunk", len(previous))
	attempts := append([]seam.OpaqueID(nil), priorAttempts...)
	candidate, id, err := a.sendSummaryChunk(ctx, job, adapter, base, firstRequest, view, previous, source, offset, chunk, budget, &firstConsumed, &firstEstimate, &attempts, retain)
	if !errors.Is(err, errContextSummaryOutputCapped) {
		if err != nil {
			a.logContextSummaryFailure(job, chunk, contextSummaryFailureReason(err))
			return "", firstConsumed, firstEstimate, attempts[len(priorAttempts):], "", err
		}
		if strings.TrimSpace(candidate) == "" {
			a.logContextSummaryFailure(job, chunk, "summary_unusable", "source_bytes", firstConsumed, "summary_bytes", len(candidate))
			return "", firstConsumed, firstEstimate, attempts[len(priorAttempts):], "", errContextSummaryUnusable
		}
		a.log.Info("message: context summary chunk completed", append([]any{"module", "message", "receipt", true,
			"operation_id", job.op.operationID, "decision", "accept_summary_chunk", "cause", "complete_response",
			"chunk", chunk, "attempt_id", id, "source_bytes", firstConsumed, "chunk_bytes", firstConsumed,
			"summary_bytes", len(candidate), "output_reserve_tokens", firstRequest.MaxTokens},
			checkBrief(candidate, sentSummaryFormat(view, firstRequest.ContextPreparationInstructions)).attrs()...)...)
		return candidate, firstConsumed, firstEstimate, attempts[len(priorAttempts):], firstRequest.ContextPreparationInstructions, nil
	}
	if firstRequest.ContextPreparationInstructions == contextbrief.CompactSummaryInstruction {
		if !firstRequest.ContextSummaryRetry && !retryAlreadyUsed {
			// A resumed compact first attempt (the full instruction could not frame the
			// chunk) gets the one retry a first attempt gets: a larger reserve, never the same bytes.
			r := a.compactRetryAfterFirstCap(ctx, job, adapter, base, view, previous, source, offset, budget,
				firstRequest, id, firstConsumed, firstEstimate, attempts, len(priorAttempts), retain, chunk, nil)
			return r.text, r.consumed, r.estimate, r.attempts, r.instruction, r.err
		}
		// The compact brief is the last fallback: a resumed compact request that was already a
		// retry and caps is exhausted; sending it again would be a second identical paid call.
		a.logContextSummaryCap(job, chunk, id, 2, firstRequest.MaxTokens, "fail", "output_cap_exhausted",
			"instruction_version", contextbrief.CompactVersion, "resumed_retry", retryAlreadyUsed)
		a.logContextSummaryFailure(job, chunk, contextSummaryFailureReason(errContextSummaryRetryExhausted), "compact_request_capped", true)
		return "", firstConsumed, firstEstimate, attempts[len(priorAttempts):], "", errContextSummaryRetryExhausted
	}
	if retryAlreadyUsed {
		a.logContextSummaryCap(job, chunk, id, 2, firstRequest.MaxTokens, compactFallbackDecision(view), "output_cap_exhausted")
		return a.compactSummaryFallback(ctx, job, adapter, base, view, previous, source, offset, budget, initialOutputTokens, firstConsumed, firstEstimate, attempts, len(priorAttempts), retain, chunk, errContextSummaryRetryExhausted)
	}
	retryTokens, reserveErr := largerContextSummaryOutputReserve(budget.ProviderWindow, initialOutputTokens)
	if reserveErr != nil {
		a.logContextSummaryCap(job, chunk, id, 1, firstRequest.MaxTokens, compactFallbackDecision(view), "retry_window_too_small")
		return a.compactSummaryFallback(ctx, job, adapter, base, view, previous, source, offset, budget, initialOutputTokens, firstConsumed, firstEstimate, attempts, len(priorAttempts), retain, chunk, errContextSummaryRetryNoSpace)
	}
	a.logContextSummaryCap(job, chunk, id, 1, firstRequest.MaxTokens, "retry", "provider_reached_output_cap",
		"retry_output_reserve_tokens", retryTokens)
	retryBase := base
	retryBase.ContextSummaryRetry = true
	retryRequest, retryConsumed, retryEstimate, fitErr := a.retryChunk(job, chunk, retryBase, view, previous, source, offset, budget.inputLimit(retryTokens), retryTokens, "")
	if fitErr != nil {
		if contextplan.LegacySourceView(view) {
			a.logContextSummaryFailure(job, chunk, "retry_window_too_small", "retry_output_reserve_tokens", retryTokens)
		}
		return a.compactSummaryFallback(ctx, job, adapter, base, view, previous, source, offset, budget, initialOutputTokens, firstConsumed, retryEstimate, attempts, len(priorAttempts), retain, chunk, errContextSummaryRetryNoSpace)
	}
	if retain != nil {
		if err = retain(retryRequest, retryConsumed, attempts); err != nil {
			return "", firstConsumed, retryEstimate, attempts[len(priorAttempts):], "", err
		}
	}
	a.logContextSummaryRequest(job, retryRequest, *budget, chunk, retryConsumed, retryEstimate,
		"retry_summary", "retry_after_output_cap", len(previous))
	retrySummary, retryID, retryErr := a.sendSummaryChunk(ctx, job, adapter, base, retryRequest, view, previous, source, offset, chunk, budget, &retryConsumed, &retryEstimate, &attempts, retain)
	if errors.Is(retryErr, errContextSummaryOutputCapped) {
		a.logContextSummaryCap(job, chunk, retryID, 2, retryRequest.MaxTokens, compactFallbackDecision(view), "output_cap_exhausted")
		return a.compactSummaryFallback(ctx, job, adapter, base, view, previous, source, offset, budget, initialOutputTokens, retryConsumed, retryEstimate, attempts, len(priorAttempts), retain, chunk, errContextSummaryRetryExhausted)
	}
	if retryErr != nil {
		a.logContextSummaryFailure(job, chunk, contextSummaryFailureReason(retryErr))
		return "", retryConsumed, retryEstimate, attempts[len(priorAttempts):], "", retryErr
	}
	if strings.TrimSpace(retrySummary) == "" {
		a.logContextSummaryFailure(job, chunk, "summary_unusable", "source_bytes", retryConsumed, "summary_bytes", len(retrySummary))
		return "", retryConsumed, retryEstimate, attempts[len(priorAttempts):], "", errContextSummaryUnusable
	}
	a.log.Info("message: context summary retry completed", append([]any{"module", "message", "receipt", true,
		"operation_id", job.op.operationID, "decision", "accept_retry_summary", "cause", "complete_response",
		"chunk", chunk, "attempt_id", retryID, "source_bytes", retryConsumed, "chunk_bytes", retryConsumed,
		"summary_bytes", len(retrySummary), "output_reserve_tokens", retryTokens},
		checkBrief(retrySummary, sentSummaryFormat(view, retryRequest.ContextPreparationInstructions)).attrs()...)...)
	return retrySummary, retryConsumed, retryEstimate, attempts[len(priorAttempts):], retryRequest.ContextPreparationInstructions, nil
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
	if _, ok := seam.ContextOverflowOf(nil, err); ok {
		return "summary_request_too_long"
	}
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
