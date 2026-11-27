package message

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	providerHTTPRetryLimit = 4
	providerHTTPMaxWait    = 60 * time.Second
)

func (a *Authority) dispatchWithHTTPRetry(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, down seam.StreamSink, wrapped *sequencedSink) (seam.DispatchOutcome, error) {
	return a.dispatchWithHTTPRetryMode(ctx, job, adapter, req, down, wrapped, false)
}

func (a *Authority) dispatchWithHiddenHTTPRetry(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, down seam.StreamSink, wrapped *sequencedSink) (seam.DispatchOutcome, error) {
	return a.dispatchWithHTTPRetryMode(ctx, job, adapter, req, down, wrapped, true)
}

func (a *Authority) dispatchWithHTTPRetryMode(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, down seam.StreamSink, wrapped *sequencedSink, hiddenOutput bool) (seam.DispatchOutcome, error) {
	previousBinding := job.httpRetryBinding
	previousBillingLane := job.httpRetryBillingLane
	expectedBinding := req.Binding
	job.httpRetryBinding = &expectedBinding
	job.httpRetryBillingLane = job.provider.metadata.BillingLaneID
	if req.RouteModel != nil && req.RouteModel.BillingLaneID != "" {
		job.httpRetryBillingLane = string(req.RouteModel.BillingLaneID)
	}
	defer func() {
		job.httpRetryBinding = previousBinding
		job.httpRetryBillingLane = previousBillingLane
	}()
	var card *providerRetryCard
	var lastFailure provider.HTTPRetryFailure
	var lastWait time.Duration
	var totalWait time.Duration
	retries := 0
	startedDelivered := false
	for attempt := 1; ; attempt++ {
		offset := &offsetSink{down: down, offset: nextSequence(wrapped)}
		if !hiddenOutput {
			offset.track = wrapped // visible output: its sequences continue wherever the stream stands at the first event
		}
		attemptSink := &providerAttemptSink{down: offset, hiddenOutput: hiddenOutput, startedDelivered: &startedDelivered}
		result, dispatchErr := a.dispatchWithUsage(ctx, job, adapter, req, attemptSink)
		failure, retryable := provider.ClassifyHTTPRetry(req.Binding, result, dispatchErr, attemptSink.streamed)
		decision, cause := retryDecision(result, dispatchErr, failure, retryable, attempt, retries)
		var delay time.Duration
		canRetry := false
		if retryable && attempt <= providerHTTPRetryLimit {
			delay, canRetry = retryDelay(failure, retries+1, totalWait)
			if canRetry {
				decision = "retry"
			} else {
				decision = "retry_exhausted"
				cause = "retry_time_budget_exceeded"
			}
		} else if retryable {
			decision, cause = "retry_exhausted", "retry_count_exhausted"
		}
		a.logHTTPAttempt(job, req.Binding, result, failure, retryable, attempt, lastWait, totalWait, decision, cause, delay, dispatchErr)
		if canRetry {
			lastFailure = failure
			if err := attemptSink.releaseForRetry(); err != nil {
				return result, errors.Join(dispatchErr, err)
			}
			if card == nil {
				card = &providerRetryCard{sink: wrapped, messageID: req.Command.MessageID}
				if err := card.start(failure); err != nil {
					return result, errors.Join(dispatchErr, err)
				}
			}
			if err := card.progress(retryProgressText(failure, delay, attempt+1)); err != nil {
				return result, errors.Join(dispatchErr, err)
			}
			waitStarted := time.Now()
			waitErr := waitForProviderRetry(ctx, delay)
			lastWait = time.Since(waitStarted)
			totalWait += lastWait
			if waitErr != nil {
				text := stoppedRetryText(failure, attempt, totalWait, "the operation was cancelled")
				closeErr := card.close(text)
				cancelErr := waitErr
				if errors.Is(waitErr, context.Canceled) || errors.Is(waitErr, context.DeadlineExceeded) {
					cause := seam.UnderlyingCause{Source: "message.provider_retry", Type: "retry_wait_cancelled", Message: "provider retry wait was cancelled"}
					cancelErr = errors.Join(waitErr, wrapped.Emit(seam.StreamEvent{Sequence: nextSequence(wrapped), EventType: seam.StreamMessageCancelled,
						MessageID: req.Command.MessageID, Terminal: true, UnderlyingCause: &cause}))
				}
				result.TerminalEventType = seam.StreamMessageCancelled
				result.Failure = nil
				return result, errors.Join(cancelErr, closeErr)
			}
			retries++
			continue
		}
		if retryable {
			lastFailure = failure
			annotateHTTPRetryFailure(&result, failure, attempt, totalWait, cause)
			if card == nil && attempt == 1 {
				cardText := stoppedRetryText(failure, attempt, totalWait, retryStopReason(cause, failure, delay))
				if err := attemptSink.finish(nil, cardText); err != nil {
					return result, errors.Join(dispatchErr, err)
				}
				return result, dispatchErr
			}
		}
		cardFailure := failure
		if retries > 0 && cardFailure.Provider == "" {
			cardFailure = lastFailure
		}
		cardText := terminalRetryText(cardFailure, retries, attempt, totalWait, result, dispatchErr, retryable)
		if err := attemptSink.finish(card, cardText); err != nil {
			dispatchErr = errors.Join(dispatchErr, err)
		}
		return result, dispatchErr
	}
}

func retryDelay(failure provider.HTTPRetryFailure, retryNumber int, totalWait time.Duration) (time.Duration, bool) {
	remaining := providerHTTPMaxWait - totalWait
	if remaining <= 0 {
		return 0, false
	}
	if failure.RetryAfterMS != nil {
		// A zero or past reset hint is no hint: back off normally rather than
		// firing every retry immediately at a rate-limited API.
		if *failure.RetryAfterMS <= 0 {
			failure.RetryAfterMS = nil
		} else {
			delay := time.Duration(*failure.RetryAfterMS) * time.Millisecond
			return delay, delay <= remaining
		}
	}
	base := 2 * time.Second << (retryNumber - 1)
	delay := base*9/10 + time.Duration(rand.Int63n(int64(base/5)+1))
	return delay, delay <= remaining
}

func waitForProviderRetry(ctx context.Context, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func retryDecision(result seam.DispatchOutcome, err error, failure provider.HTTPRetryFailure, retryable bool, attempt, retries int) (string, string) {
	if err == nil && result.TerminalEventType == seam.StreamMessageCompleted {
		if retries > 0 {
			return "recovered", "provider_response_completed"
		}
		return "completed", "provider_response_completed"
	}
	if retryable {
		return "retry_candidate", failure.Cause
	}
	if err != nil {
		return "terminal", typedCauseType(err)
	}
	return "terminal", "provider_terminal_without_error"
}

func (a *Authority) logHTTPAttempt(job *dispatchJob, binding seam.BindingCoordinate, result seam.DispatchOutcome,
	failure provider.HTTPRetryFailure, retryable bool, attempt int, wait, total time.Duration, decision, cause string,
	nextWait time.Duration, dispatchErr error) {
	status, requestID := observedHTTPIdentity(result)
	if failure.Status > 0 {
		status, requestID = failure.Status, failure.RequestID
	} else if retryable && failure.Cause != "" {
		status = "transport_error:" + failure.Cause
	}
	if cause == "retry_candidate" && retryable {
		cause = failure.Cause
	}
	// Everything the host can word goes through the same redact-and-bound rule as
	// the cause message: cause is the classifier's cause, request_id is the raw
	// upstream request-id / x-request-id header (anthropic/client.go:133-146),
	// and a transport_error status embeds the cause. The remaining attributes are
	// left verbatim because they are Gormlin constants or configured ids, never
	// response text: operation_id/trace_id, config_revision, the binding ids,
	// execution_mode, decision, and the attempt counters.
	_, loggedCause, _ := boundPolicyCause(cause)
	_, loggedRequestID, _ := boundPolicyCause(requestID)
	loggedStatus := status
	if text, ok := status.(string); ok {
		_, loggedStatus, _ = boundPolicyCause(text)
	}
	attrs := []any{
		"operation_id", job.op.operationID, "config_revision", job.op.configRevision,
		"model_binding_id", binding.ModelBindingID, "account_id", binding.AccountID,
		"route_type_id", binding.RouteTypeID, "route_instance_id", binding.RouteInstanceID,
		"route_generation", binding.RouteGeneration, "vendor_model_id", binding.VendorModelID,
		"execution_mode", binding.ExecutionMode,
		"attempt", attempt, "max_attempts", providerHTTPRetryLimit + 1,
		"status", loggedStatus, "request_id", loggedRequestID, "wait_ms", wait.Milliseconds(),
		"total_wait_ms", total.Milliseconds(), "next_wait_ms", nextWait.Milliseconds(), "decision", decision, "cause", loggedCause,
		"effect_started", result.Started != nil && *result.Started,
	}
	// cause names the class; the failure's own message and classified cause say
	// why. A terminal attempt that carried only the class left the operator with
	// an unactionable receipt.
	attrs = append(attrs, dispatchCauseFields(dispatchErr, result.Failure, cause)...)
	a.logWith(job.op.operationID, job.op.traceID).Info("message: provider HTTP attempt", attrs...)
}

func observedHTTPIdentity(result seam.DispatchOutcome) (any, string) {
	for i := len(result.Evidence) - 1; i >= 0; i-- {
		evidence := result.Evidence[i]
		var status int
		if _, err := fmt.Sscanf(evidence.ProviderStatus, "%d", &status); err == nil {
			return status, evidence.ProviderRequestID
		}
		if strings.HasPrefix(evidence.ProviderStatus, "transport_error:") {
			return evidence.ProviderStatus, evidence.ProviderRequestID
		}
		if evidence.ProviderRequestID != "" {
			return 0, evidence.ProviderRequestID
		}
	}
	return 0, ""
}

func annotateHTTPRetryFailure(result *seam.DispatchOutcome, failure provider.HTTPRetryFailure, attempts int, total time.Duration, cause string) {
	var typed seam.TypedError
	if result.Failure != nil {
		typed = *result.Failure
	} else {
		typed = seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider,
			Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionManual, Presentation: seam.PresentationTransient,
			UnderlyingCause: seam.UnderlyingCause{Source: "provider." + strings.ToLower(failure.Provider), Type: failure.Cause}}
	}
	name := retryFailureName(failure)
	summary := fmt.Sprintf(" %s failed after %d attempts and %s total wait.", name, attempts, retryDuration(total))
	if cause == "retry_time_budget_exceeded" {
		summary += " The retry stopped because the provider's requested wait exceeded Gormlin's 60-second retry budget."
	} else if cause == "retry_count_exhausted" {
		summary += " The retry limit was reached."
	}
	typed.Message = strings.TrimSpace(typed.Message + summary)
	if failure.Status > 0 {
		typed.UnderlyingCause.ProviderStatus = fmt.Sprint(failure.Status)
	}
	if failure.RequestID != "" {
		typed.UnderlyingCause.ProviderRequestID = failure.RequestID
	}
	result.Failure = &typed
}
