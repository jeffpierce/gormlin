package message

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retryWithoutRejectedItem sends the request once more after the provider
// refused one item replayed from this chat's own history. The adapter has
// already recorded the item and leaves it out of this and every later request
// (openai rejection_detail.go), so a chat is never stuck on its own history.
// When the retry cannot run, the turn ends with the plain refusal and the next
// turn sends the history without that item.
func (a *Authority) retryWithoutRejectedItem(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, wrapped *sequencedSink, guard *overflowGuardSink,
	first seam.DispatchOutcome, firstErr error, log *slog.Logger) (seam.DispatchOutcome, *overflowGuardSink, error) {
	reason := ""
	switch {
	case ctx.Err() != nil:
		reason = "cancelled"
	case job.policySuspended:
		reason = "policy_suspended"
	case guard.output:
		reason = "output_already_streamed"
	}
	if reason != "" {
		log.Warn("message: provider rejected an item replayed from history", "recovery", "not_attempted", "not_attempted_reason", reason,
			"effect", "the turn ends with the provider's refusal; the next request leaves the item out")
		return first, guard, firstErr
	}
	log.Info("message: provider rejected an item replayed from history", "receipt", true, "recovery", "retry_without_item",
		"effect", "the request is sent again without that item, and so is every later request for this account")
	retryGuard := &overflowGuardSink{down: wrapped}
	retry, retryErr := a.dispatchWithHTTPRetry(ctx, job, adapter, req, retryGuard, wrapped)
	result, causeType := "completed", ""
	switch {
	case ctx.Err() != nil:
		result = "cancelled"
	case retryErr != nil || retry.TerminalEventType != seam.StreamMessageCompleted:
		result, causeType = "failed", retryFailureCode(retry, retryErr)
	}
	log.Log(ctx, warnWhen(result == "failed"), "message: replayed item rejection recovery finished", "receipt", true,
		"retry_outcome", result, "retry_usage_attempt_id", job.currentUsageAttemptID, "retry_cause_type", causeType)
	return retry, retryGuard, retryErr
}
