package message

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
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
	st := &httpRetryState{job: job, adapter: adapter, req: req, down: down, wrapped: wrapped, hiddenOutput: hiddenOutput}
	for attempt := 1; ; attempt++ {
		result, dispatchErr, retry := a.httpAttempt(ctx, st, attempt)
		if !retry {
			return result, dispatchErr
		}
	}
}

// httpRetryState is what the retry loop carries from one attempt to the next.
type httpRetryState struct {
	job                 *dispatchJob
	adapter             seam.ProviderAdapter
	req                 seam.DispatchRequest
	down                seam.StreamSink
	wrapped             *sequencedSink
	hiddenOutput        bool
	card                *providerRetryCard
	lastFailure         provider.HTTPRetryFailure
	lastWait, totalWait time.Duration
	retries             int
	startedDelivered    bool
	previousAttemptUnit string // unit_id of the attempt this one retries
}

// httpAttempt is one pass of the retry loop under its own unit
// (message.provider_attempt). The adapter's attempt units are its children, so
// the HTTP failure an adapter saw and the decision taken on it share a parent;
// the unit ends after the decision, and for a retry after the wait, so a
// superseded attempt names the actual failure and the retry that replaced it
// names it back (retry_of_unit_id). retry reports that the loop goes on.
func (a *Authority) httpAttempt(ctx context.Context, st *httpRetryState, attempt int) (result seam.DispatchOutcome, dispatchErr error, retry bool) {
	job, req, wrapped := st.job, st.req, st.wrapped
	ctx, unit := diag.StartUnit(ctx, a.unitLog(), diag.UnitSpec{Kind: UnitKindProviderAttempt,
		OperationID: job.op.operationID, TraceID: job.op.traceID})
	// The adapter attempts under this pass share record: an attempt the loop
	// would retry is held open until the decision below settles it.
	record := &provider.AttemptRecord{}
	end := providerAttemptEnd{unit: unit, record: record}
	defer unit.End(&end.err)
	defer record.Settle(false, "owner_ended") // no held attempt outlives its owner
	if st.previousAttemptUnit != "" {
		unit.Set("retry_of_unit_id", st.previousAttemptUnit)
	}
	offset := &offsetSink{down: st.down, offset: nextSequence(wrapped)}
	if !st.hiddenOutput {
		offset.track = wrapped // visible output: its sequences continue wherever the stream stands at the first event
	}
	attemptSink := &providerAttemptSink{down: offset, hiddenOutput: st.hiddenOutput, startedDelivered: &st.startedDelivered}
	ctx = provider.WithHTTPAttempt(ctx, provider.HTTPAttempt{Owner: UnitKindProviderAttempt, Attempt: attempt,
		ConfigRevision: job.op.configRevision.String(), Record: record, OutputStarted: func() bool { return attemptSink.streamed }})
	stopDispatch := unit.Stage("dispatch")
	result, dispatchErr = a.dispatchWithUsage(ctx, job, st.adapter, req, attemptSink)
	stopDispatch()
	var failure provider.HTTPRetryFailure
	var retryable bool
	var inboxErr *inboxDispatchWriteError
	// A local write error is not a provider network failure, even when its
	// underlying error is a timeout. Do not send the provider request again.
	if errors.As(dispatchErr, &inboxErr) {
		job.inboxDeliveryWriteFailed = inboxErr.markDelivery
	} else {
		failure, retryable = provider.ClassifyHTTPRetry(req.Binding, result, dispatchErr, attemptSink.streamed)
	}
	decision, cause := retryDecision(result, dispatchErr, failure, retryable, attempt, st.retries)
	var delay time.Duration
	canRetry := false
	if retryable && attempt <= providerHTTPRetryLimit {
		delay, canRetry = retryDelay(failure, st.retries+1, st.totalWait)
		if canRetry {
			decision = "retry"
		} else {
			decision = "retry_exhausted"
			cause = "retry_time_budget_exceeded"
		}
	} else if retryable {
		decision, cause = "retry_exhausted", "retry_count_exhausted"
	}
	noteHTTPAttempt(unit, job, req.Binding, result, failure, retryable, attempt, st.lastWait, st.totalWait, decision, cause, delay, dispatchErr)
	end.result, end.failure, end.dispatchErr, end.decision = result, failure, dispatchErr, decision
	if canRetry {
		st.lastFailure = failure
		st.previousAttemptUnit = unit.UnitID()
		if err := attemptSink.releaseForRetry(); err != nil {
			return result, end.terminalDelivery(dispatchErr, err), false
		}
		if st.card == nil {
			st.card = &providerRetryCard{sink: wrapped, messageID: req.Command.MessageID}
			if err := st.card.start(failure); err != nil {
				return result, end.terminalDelivery(dispatchErr, err), false
			}
		}
		if err := st.card.progress(retryProgressText(failure, delay, attempt+1)); err != nil {
			return result, end.terminalDelivery(dispatchErr, err), false
		}
		// Decided and announced; the failed adapter attempt is superseded only
		// once the wait completes and the next attempt goes out (below).
		stopWait := unit.Stage("retry_wait")
		waitStarted := time.Now()
		waitErr := waitForProviderRetry(ctx, delay)
		stopWait()
		st.lastWait = time.Since(waitStarted)
		st.totalWait += st.lastWait
		if waitErr != nil {
			text := stoppedRetryText(failure, attempt, st.totalWait, "the operation was cancelled")
			closeErr := st.card.close(text)
			var emitErr error
			if errors.Is(waitErr, context.Canceled) || errors.Is(waitErr, context.DeadlineExceeded) {
				cause := seam.UnderlyingCause{Source: "message.provider_retry", Type: "retry_wait_cancelled", Message: "provider retry wait was cancelled"}
				emitErr = wrapped.Emit(seam.StreamEvent{Sequence: nextSequence(wrapped), EventType: seam.StreamMessageCancelled,
					MessageID: req.Command.MessageID, Terminal: true, UnderlyingCause: &cause})
			}
			result.TerminalEventType = seam.StreamMessageCancelled
			result.Failure = nil
			// No retry went out: the held adapter attempt keeps its own failure.
			record.Settle(false, "retry_wait_cancelled")
			// A card that would not close or a cancelled terminal that could not
			// be passed on is a delivery failure the event keeps.
			end.waitCancelled(waitErr, errors.Join(emitErr, closeErr))
			return result, errors.Join(waitErr, emitErr, closeErr), false
		}
		st.retries++
		record.Settle(true, decision)
		end.superseded()
		return result, dispatchErr, true
	}
	if retryable {
		st.lastFailure = failure
		annotateHTTPRetryFailure(&result, failure, attempt, st.totalWait, cause)
		end.result = result
		if st.card == nil && attempt == 1 {
			cardText := stoppedRetryText(failure, attempt, st.totalWait, retryStopReason(cause, failure, delay))
			if err := attemptSink.finish(nil, cardText); err != nil {
				return result, end.terminalDelivery(dispatchErr, err), false
			}
			return result, end.terminal(dispatchErr), false
		}
	}
	cardFailure := failure
	if st.retries > 0 && cardFailure.Provider == "" {
		cardFailure = st.lastFailure
	}
	cardText := terminalRetryText(cardFailure, st.retries, attempt, st.totalWait, result, dispatchErr, retryable)
	if err := attemptSink.finish(st.card, cardText); err != nil {
		return result, end.terminalDelivery(dispatchErr, err), false
	}
	return result, end.terminal(dispatchErr), false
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
