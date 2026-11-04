package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// imageInputRejection is implemented by a provider error saying the provider
// refused the request's images before generating anything (Ollama's "model
// does not support multimodal requests": internal/provider/ollama
// request_images.go). It is reached only when Gormlin's facts did not say the
// model refuses images: unknown modalities, or vision reported.
type imageInputRejection interface{ ImageInputRejected() bool }

func providerRejectedImages(err error) bool {
	var rejection imageInputRejection
	return errors.As(err, &rejection) && rejection.ImageInputRejected()
}

// recoverImageRejection is the image counterpart of the overflow
// compact-and-retry, run on the first answer of one provider request. When the
// provider refused the request's images and the newest admitted message
// carries none, the images it refused are earlier ones (or an inbox item
// delivered into this running turn): the request is sent once more in the
// same operation with every image as a not-accepted placeholder, and every
// later request of the operation does the same. A newest admitted message that
// carries an image keeps the provider's named refusal, which tells the user to
// remove it. The returned guard is the one whose output the overflow recovery
// then judges.
func (a *Authority) recoverImageRejection(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, wrapped *sequencedSink, guard *overflowGuardSink,
	first seam.DispatchOutcome, firstErr error) (seam.DispatchOutcome, *overflowGuardSink, error) {
	if !providerRejectedImages(firstErr) {
		return first, guard, firstErr
	}
	log := a.logWith(job.op.operationID, job.op.traceID).With("decision_point", "image_rejection_recovery",
		"conversation_id", job.cmd.ConversationID, "model", req.Binding.VendorModelID,
		"route_instance_id", req.Binding.RouteInstanceID, "reason", "image_input_not_accepted",
		"basis", outcome.ImageBasisProvider, "provider_cause_type", dispatchCause(firstErr, ctx).Type,
		"input_modalities", inputModalities(req.RouteModel), "rejected_usage_attempt_id", job.currentUsageAttemptID)
	if reason := imageRejectionRefusal(ctx, job, req, guard); reason != "" {
		log.Warn("message: provider rejected images", "recovery", "not_attempted", "not_attempted_reason", reason,
			"effect", "the turn ends with the provider's refusal")
		return first, guard, firstErr
	}
	log.Info("message: provider rejected images", "receipt", true, "recovery", "retry_with_placeholders",
		"effect", "the request is retried with placeholders in place of the images")
	job.providerRejectedImages = true
	retryGuard := &overflowGuardSink{down: wrapped}
	retry, retryErr := a.dispatchWithHTTPRetry(ctx, job, adapter, req, retryGuard, wrapped)
	result, causeType := "completed", ""
	switch {
	case ctx.Err() != nil:
		result = "cancelled"
	case retryErr != nil || retry.TerminalEventType != seam.StreamMessageCompleted:
		result, causeType = "failed", retryFailureCode(retry, retryErr)
	}
	log.Log(ctx, warnWhen(result == "failed"), "message: image rejection recovery finished", "receipt", true, "retry_outcome", result,
		"effect", "retry "+result+" after the provider rejected images",
		"retry_usage_attempt_id", job.currentUsageAttemptID, "retry_cause_type", causeType)
	return retry, retryGuard, retryErr
}

// imageRejectionRefusal names why a provider image rejection is not retried
// with placeholders; "" means the retry proceeds.
func imageRejectionRefusal(ctx context.Context, job *dispatchJob, req seam.DispatchRequest, guard *overflowGuardSink) string {
	switch {
	case job.providerRejectedImages:
		return "already_retried" // the placeholders themselves were rejected
	case ctx.Err() != nil:
		return "cancelled"
	case job.policySuspended:
		return "policy_suspended"
	case req.Purpose != "":
		return "preparation_request"
	case guard.output:
		return "output_already_streamed"
	}
	images, err := newestAdmittedImages(ctx, req)
	switch {
	case err != nil:
		return "newest_message_unreadable"
	case images > 0:
		return "newest_message_has_image"
	}
	return ""
}

// newestAdmittedImages counts the images the newest admitted message itself
// attaches, with a planning walk that reads no object.
func newestAdmittedImages(ctx context.Context, req seam.DispatchRequest) (int, error) {
	plan := &imageHydrator{ctx: ctx, planning: true, limit: requestImageLimit, newest: findNewestMessage(req),
		delivery: imageDelivery{supported: true, toolResults: true, assistant: true}}
	if !plan.newest.admitted {
		return 0, nil
	}
	if _, err := plan.request(req); err != nil {
		return 0, err
	}
	return plan.tally.pinnedImages, nil
}
