package message

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	contextSummaryMinimumOutputTokens = int64(2048)
	contextSummaryPreferredOutputCap  = int64(32768)
	contextSummaryRetryOutputCap      = int64(65536)
	contextSummaryMinimumBytes        = 256
	contextSummaryMaximumFloorBytes   = 8192
)

var (
	errContextSummaryOutputCapped   = errors.New("context summary response reached its output cap")
	errContextSummaryRetryExhausted = errors.New("context summary retry also reached its output cap")
	errContextSummaryRetryNoSpace   = errors.New("context summary window cannot fit a larger retry reserve and source")
	errContextSummaryTooShort       = errors.New("context summary fell below its minimum size relative to the source")
	errContextSummaryToolUse        = errors.New("context summary requested a tool; no tool was executed")
	errContextSummaryUnusable       = errors.New("context summary produced no usable bounded summary")
)

type contextSummaryFloorError struct {
	InputBytes, SummaryBytes, MinimumBytes int
}

func (e contextSummaryFloorError) Error() string {
	return fmt.Sprintf("context summary has %d bytes for %d source bytes; minimum is %d", e.SummaryBytes, e.InputBytes, e.MinimumBytes)
}

func (e contextSummaryFloorError) Unwrap() error { return errContextSummaryTooShort }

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

func contextSummaryFloor(inputBytes int) int {
	return min(contextSummaryMaximumFloorBytes, max(contextSummaryMinimumBytes, inputBytes/100))
}

func validateContextSummaryFloor(summary, previous string, sourceBytes int) error {
	inputBytes := len(previous) + sourceBytes
	minimum := contextSummaryFloor(inputBytes)
	if len(summary) < minimum {
		return contextSummaryFloorError{InputBytes: inputBytes, SummaryBytes: len(summary), MinimumBytes: minimum}
	}
	return nil
}

type retainContextSummaryRetry func(request seam.DispatchRequest, consumed int, attempts []seam.OpaqueID) error

func (a *Authority) summarizeContextChunkWithRetry(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	base, firstRequest seam.DispatchRequest, previous, remaining string, window, initialOutputTokens int64,
	firstConsumed int, firstEstimate int64, retryAlreadyUsed bool, priorAttempts []seam.OpaqueID,
	retain retainContextSummaryRetry, chunk int) (string, int, int64, []seam.OpaqueID, error) {
	a.logContextSummaryRequest(job, firstRequest, window, chunk, firstConsumed, firstEstimate, "dispatch_summary",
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
		if err = validateContextSummaryFloor(candidate, previous, firstConsumed); err != nil {
			a.logContextSummaryFailure(job, chunk, "summary_below_floor", "source_bytes", firstConsumed,
				"summary_bytes", len(candidate), "minimum_summary_bytes", contextSummaryFloor(len(previous)+firstConsumed))
			return "", firstConsumed, firstEstimate, attempts[len(priorAttempts):], err
		}
		a.log.Info("message: context summary chunk completed", "module", "message", "receipt", true,
			"operation_id", job.op.operationID, "decision", "accept_summary_chunk", "cause", "complete_response_within_floor",
			"chunk", chunk, "attempt_id", id, "source_bytes", firstConsumed,
			"summary_bytes", len(candidate), "output_reserve_tokens", firstRequest.MaxTokens)
		return candidate, firstConsumed, firstEstimate, attempts[len(priorAttempts):], nil
	}
	if retryAlreadyUsed {
		a.logContextSummaryCap(job, chunk, id, 2, firstRequest.MaxTokens, "fail", "output_cap_exhausted")
		return "", firstConsumed, firstEstimate, attempts[len(priorAttempts):], errContextSummaryRetryExhausted
	}
	retryTokens, reserveErr := largerContextSummaryOutputReserve(window, initialOutputTokens)
	if reserveErr != nil {
		a.logContextSummaryCap(job, chunk, id, 1, firstRequest.MaxTokens, "fail", "retry_window_too_small")
		return "", firstConsumed, firstEstimate, attempts[len(priorAttempts):], errContextSummaryRetryNoSpace
	}
	a.logContextSummaryCap(job, chunk, id, 1, firstRequest.MaxTokens, "retry", "provider_reached_output_cap",
		"retry_output_reserve_tokens", retryTokens)
	retryBase := base
	retryBase.ContextSummaryRetry = true
	retryRequest, retryConsumed, retryEstimate, fitErr := nextContextSummaryChunk(retryBase, previous, remaining, window, retryTokens)
	if fitErr != nil {
		a.logContextSummaryFailure(job, chunk, "retry_window_too_small", "retry_output_reserve_tokens", retryTokens)
		return "", firstConsumed, retryEstimate, attempts[len(priorAttempts):], errContextSummaryRetryNoSpace
	}
	if retain != nil {
		if err = retain(retryRequest, retryConsumed, attempts); err != nil {
			return "", firstConsumed, retryEstimate, attempts[len(priorAttempts):], err
		}
	}
	a.logContextSummaryRequest(job, retryRequest, window, chunk, retryConsumed, retryEstimate,
		"retry_summary", "retry_after_output_cap", len(previous))
	retrySummary, retryID, retryErr := a.summarizeContextChunk(ctx, job, adapter, retryRequest)
	if retryID != "" {
		attempts = append(attempts, retryID)
	}
	if errors.Is(retryErr, errContextSummaryOutputCapped) {
		a.logContextSummaryCap(job, chunk, retryID, 2, retryRequest.MaxTokens, "fail", "output_cap_exhausted")
		return "", retryConsumed, retryEstimate, attempts[len(priorAttempts):], errContextSummaryRetryExhausted
	}
	if retryErr != nil {
		a.logContextSummaryFailure(job, chunk, contextSummaryFailureReason(retryErr))
		return "", retryConsumed, retryEstimate, attempts[len(priorAttempts):], retryErr
	}
	if err = validateContextSummaryFloor(retrySummary, previous, retryConsumed); err != nil {
		a.logContextSummaryFailure(job, chunk, "summary_below_floor", "source_bytes", retryConsumed,
			"summary_bytes", len(retrySummary), "minimum_summary_bytes", contextSummaryFloor(len(previous)+retryConsumed))
		return "", retryConsumed, retryEstimate, attempts[len(priorAttempts):], err
	}
	a.log.Info("message: context summary retry completed", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, "decision", "accept_retry_summary", "cause", "complete_response_within_floor",
		"chunk", chunk, "attempt_id", retryID, "source_bytes", retryConsumed,
		"summary_bytes", len(retrySummary), "output_reserve_tokens", retryTokens)
	return retrySummary, retryConsumed, retryEstimate, attempts[len(priorAttempts):], nil
}

func (a *Authority) logContextSummaryRequest(job *dispatchJob, request seam.DispatchRequest, window int64,
	chunk, sourceBytes int, estimated int64, decision, cause string, previousBytes int) {
	a.log.Info("message: context summary request prepared", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, "decision", decision, "cause", cause,
		"chunk", chunk, "source_bytes", sourceBytes, "previous_summary_bytes", previousBytes,
		"estimated_input_tokens", estimated, "input_budget_tokens", window-request.MaxTokens,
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
	var retained contextplan.RetainedEnvelopeTooLarge
	switch {
	case errors.As(err, &retained):
		return "retained_source_too_large"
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
