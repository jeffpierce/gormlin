package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// generatedImageReplayRejection is implemented by a provider error saying the
// provider refused a request because of an earlier generated image sent back
// as a replayed item (OpenAI, for an organization with Zero Data Retention:
// internal/provider/openai response_helpers.go).
type generatedImageReplayRejection interface{ GeneratedImageReplayRejected() bool }

// replayedItemRejection is implemented by a provider error naming one item the
// request replayed from the chat's own history (OpenAI: "Item with id 'rs_…'
// not found"). The adapter leaves that item out of later requests, so one
// more request is the recovery; the account keeps every other replay.
type replayedItemRejection interface{ ReplayedHistoryItemRejected() string }

// recoverImageReplayRejection sends a request again, once, when the provider
// refused it over a replayed generated image. The account is remembered for
// the life of the process, so the retry and every later request for that
// account carry the image as the text note instead of the item. An account
// the provider accepts the item from is never affected: it keeps the replay.
// Cost: one refused request per account per process start.
func (a *Authority) recoverImageReplayRejection(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, wrapped *sequencedSink, guard *overflowGuardSink,
	first seam.DispatchOutcome, firstErr error) (seam.DispatchOutcome, *overflowGuardSink, error) {
	var rejection generatedImageReplayRejection
	var item replayedItemRejection
	imageRefused := errors.As(firstErr, &rejection) && rejection.GeneratedImageReplayRejected()
	namedItem := ""
	if errors.As(firstErr, &item) {
		namedItem = item.ReplayedHistoryItemRejected()
	}
	if !imageRefused && namedItem == "" {
		return first, guard, firstErr
	}
	log := a.logWith(job.op.operationID, job.op.traceID).With("decision_point", "image_replay_rejection_recovery",
		"conversation_id", job.cmd.ConversationID, "model", req.Binding.VendorModelID, "account_id", req.Binding.AccountID,
		"route_instance_id", req.Binding.RouteInstanceID, "provider_cause_type", dispatchCause(firstErr, ctx).Type,
		"rejected_usage_attempt_id", job.currentUsageAttemptID, "rejected_item", namedItem)
	if !imageRefused {
		return a.retryWithoutRejectedItem(ctx, job, adapter, req, wrapped, guard, first, firstErr, log)
	}
	a.imageReplayRefused.Store(req.Binding.AccountID, true)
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
		log.Warn("message: provider rejected a replayed generated image", "recovery", "not_attempted", "not_attempted_reason", reason,
			"effect", "the turn ends with the provider's refusal; later requests for this account send the note")
		return first, guard, firstErr
	}
	log.Info("message: provider rejected a replayed generated image", "receipt", true, "recovery", "retry_with_note",
		"effect", "the request is sent again with a text note in place of the image, and so is every later request for this account")
	retryGuard := &overflowGuardSink{down: wrapped}
	retry, retryErr := a.dispatchWithHTTPRetry(ctx, job, adapter, req, retryGuard, wrapped)
	result, causeType := "completed", ""
	switch {
	case ctx.Err() != nil:
		result = "cancelled"
	case retryErr != nil || retry.TerminalEventType != seam.StreamMessageCompleted:
		result, causeType = "failed", retryFailureCode(retry, retryErr)
	}
	log.Log(ctx, warnWhen(result == "failed"), "message: image replay rejection recovery finished", "receipt", true,
		"retry_outcome", result, "retry_usage_attempt_id", job.currentUsageAttemptID, "retry_cause_type", causeType)
	return retry, retryGuard, retryErr
}
