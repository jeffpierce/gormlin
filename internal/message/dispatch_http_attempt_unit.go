package message

import (
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// UnitKindProviderAttempt is the unit_kind of one pass of the HTTP retry loop
// (dispatch_http_retry.go): the adapter dispatch it ran, the retry decision on
// what the adapter saw, and for a retry the wait before the next pass. The
// adapter's own attempt units are its children.
const UnitKindProviderAttempt = "message.provider_attempt"

// unitLog is the logger the authority's units write through: the module only,
// because a unit writes its own operation and trace ids.
func (a *Authority) unitLog() *slog.Logger {
	if a.log == nil {
		return nil
	}
	return a.log.With(seam.LogKeyModule, string(seam.ModuleMessage))
}

// providerAttemptEnd settles one attempt's unit. Its outcome is the retry
// decision's: superseded for a retry (the cause is the actual HTTP failure)
// and cancelled when the wait was cancelled. When the loop stops, an adapter
// attempt that ran is the outcome and severity of record (its own failure,
// settled with retry_decision), so this unit writes no second ERROR and never
// turns a refusal into a failure; only when no adapter attempt ran is this
// unit the record, failed with its own cause. A failure to deliver the answer
// downstream is this unit's own and always its outcome.
type providerAttemptEnd struct {
	unit        *diag.Unit
	record      *provider.AttemptRecord
	err         error // what the unit ends with
	result      seam.DispatchOutcome
	failure     provider.HTTPRetryFailure
	dispatchErr error
	decision    string
	deliveryErr error // the answer could not be passed downstream
}

// sendEffect is what the adapter's outcome shows about the request: none when
// it says nothing was sent, observed when it says so or a host status came
// back, and unknown otherwise. A missing Started is not a send: an adapter
// leaves it unset exactly when it cannot tell (an uncertain send).
func (e *providerAttemptEnd) sendEffect() seam.EffectState {
	switch {
	case e.result.Started != nil && !*e.result.Started:
		return seam.EffectNone
	case e.result.Started != nil, e.failure.Status > 0:
		return seam.EffectObserved
	}
	if status, _ := observedHTTPIdentity(e.result); status != 0 {
		return seam.EffectObserved
	}
	return seam.EffectUnknown
}

// superseded ends a retried attempt: the cause is the failure that was retried.
func (e *providerAttemptEnd) superseded() {
	e.unit.SetOutcome(seam.UnitOutcomeSuperseded)
	e.unit.SetEffect(e.failureEffect())
	e.unit.SetCause(e.httpCause("retried"))
}

// waitCancelled ends an attempt whose retry wait was cancelled: the failure it
// would have retried stays in the cause chain.
func (e *providerAttemptEnd) waitCancelled(waitErr error) {
	e.err = waitErr
	c := e.httpCause("retry_wait_cancelled")
	c.Code, c.Source, c.Type = seam.CodeCancelled, "message.provider_retry", "retry_wait_cancelled"
	c.Detail = "The wait before the next provider attempt was cancelled; " + c.Detail
	e.unit.SetEffect(e.failureEffect())
	e.unit.SetCause(c)
}

// terminalDelivery ends an attempt whose answer could not be passed on:
// deliveryErr is kept apart so the unit fails on it, not on the adapter's end.
func (e *providerAttemptEnd) terminalDelivery(dispatchErr, deliveryErr error) error {
	e.deliveryErr = deliveryErr
	return e.terminal(errors.Join(dispatchErr, deliveryErr))
}

// terminal ends an attempt the loop did not retry and returns err unchanged.
// It settles any adapter attempt still held first, with its own outcome.
func (e *providerAttemptEnd) terminal(err error) error {
	e.err = err
	e.record.Settle(false, e.decision)
	completed := err == nil && e.result.TerminalEventType == seam.StreamMessageCompleted
	switch {
	case e.deliveryErr != nil:
		e.unit.SetOutcome(seam.UnitOutcomeFailed)
		e.unit.Set("outcome_of_record", "provider_attempt")
		if e.result.TerminalEventType == seam.StreamMessageCompleted {
			e.unit.SetEffect(seam.EffectCommitted)
		} else {
			e.unit.SetEffect(e.sendEffect())
		}
		e.unit.SetCause(e.deliveryCause())
	case completed:
		e.unit.SetEffect(seam.EffectCommitted)
	case e.record.AdapterRan():
		// The adapter's own event records this end (for a stopped retry, the
		// actual failure with retry_decision); this unit names the decision.
		e.unit.SetOutcome(seam.UnitOutcomeCompleted)
		e.unit.Set("outcome_of_record", "adapter_attempt")
		if e.failure.Provider != "" {
			e.unit.SetEffect(e.failureEffect())
			e.unit.SetCause(e.httpCause("retries_stopped"))
			break
		}
		e.unit.SetEffect(e.sendEffect())
		if c, ok := durableDispatchCause(err, e.result.Failure); ok {
			e.unit.SetCause(c)
		}
	case e.failure.Provider != "":
		// Retryable, retries stopped, and no adapter attempt event exists: this
		// unit is the one that gave up and the record of it.
		e.unit.SetOutcome(seam.UnitOutcomeFailed)
		e.unit.SetEffect(e.failureEffect())
		e.unit.SetCause(e.httpCause("retries_stopped"))
	default:
		// No adapter attempt event exists (the request was refused before an
		// adapter ran, or the adapter writes none): this unit is the record.
		e.unit.Set("outcome_of_record", "provider_attempt")
		if e.result.Started != nil && *e.result.Started {
			e.unit.SetEffect(seam.EffectObserved)
		} else {
			e.unit.SetEffect(seam.EffectNone) // nothing reports a request sent
		}
		if err == nil {
			// No Go error is not success: a typed failure, or no completed
			// terminal, is what the adapter reported.
			e.unit.SetOutcome(e.noErrorOutcome())
			e.unit.SetCause(e.noErrorCause())
			break
		}
		if c, ok := durableDispatchCause(err, e.result.Failure); ok {
			e.unit.SetCause(c)
		}
	}
	return err
}

// noErrorOutcome is the outcome of an attempt that ended without a Go error
// and without a completed terminal.
func (e *providerAttemptEnd) noErrorOutcome() seam.UnitOutcome {
	if e.result.Failure == nil && e.result.TerminalEventType == seam.StreamMessageCancelled {
		return seam.UnitOutcomeCancelled
	}
	return seam.UnitOutcomeFailed
}

func (e *providerAttemptEnd) noErrorCause() seam.Cause {
	if c, ok := durableDispatchCause(nil, e.result.Failure); ok {
		return c
	}
	terminal := string(e.result.TerminalEventType)
	if terminal == "" {
		terminal = "none"
	}
	return seam.Cause{Code: seam.CodeStreamTerminalLost, Source: "message.provider_attempt", Type: "no_completed_terminal",
		Phase: seam.PhaseStream, Detail: "The provider attempt returned no error and no completed reply (terminal " + terminal + ").",
		Chain: []string{"terminal_event_type=" + terminal}}
}

// deliveryCause is the downstream delivery failure, with the adapter's own
// end kept beneath it.
func (e *providerAttemptEnd) deliveryCause() seam.Cause {
	c := seam.Cause{Source: "message.provider_attempt", Type: "delivery_failed", Phase: seam.PhaseCommit,
		Detail: "The provider's answer could not be passed on to the conversation.",
		Chain:  []string{policyText(e.deliveryErr.Error())}}
	if dc, ok := durableDispatchCause(e.dispatchErr, e.result.Failure); ok {
		c.Chain = append(c.Chain, policyText(dc.Source+":"+dc.Type+": "+dc.Detail))
	}
	return c
}

// failureEffect: a status means the host read the request and answered; a
// retried transport failure leaves the effect unknown.
func (e *providerAttemptEnd) failureEffect() seam.EffectState {
	switch {
	case e.result.Started != nil && !*e.result.Started:
		return seam.EffectNone
	case e.failure.Status > 0:
		return seam.EffectObserved
	}
	return seam.EffectUnknown
}

// httpCause is the actual HTTP failure, in bounded facts only: the provider
// name, status, classifier cause and request id, never response text.
func (e *providerAttemptEnd) httpCause(stage string) seam.Cause {
	f := e.failure
	c := seam.Cause{Code: seam.CodeProviderRejected, Source: "provider." + strings.ToLower(strings.ReplaceAll(f.Provider, " ", "_")),
		Type: f.Cause, Phase: seam.PhaseProvider, Retryability: seam.RetrySafeAfterBackoff,
		Detail: retryFailureName(f) + " (" + stage + ")."}
	if f.Status > 0 {
		c.Chain = append(c.Chain, "provider_status="+strconv.Itoa(f.Status))
	}
	if f.RequestID != "" {
		c.Chain = append(c.Chain, "provider_request_id="+f.RequestID)
	}
	if dc, ok := durableDispatchCause(e.dispatchErr, e.result.Failure); ok {
		c.Chain = append(c.Chain, dc.Source+":"+dc.Type+": "+dc.Detail)
	}
	// The classifier's cause and the request id are host-controlled text, so
	// every part goes through the receipt's redact-and-bound rule.
	c.Source, c.Type, c.Detail = policyText(c.Source), policyText(c.Type), policyText(c.Detail)
	for i := range c.Chain {
		c.Chain[i] = policyText(c.Chain[i])
	}
	return c
}

func policyText(s string) string {
	_, bounded, _ := boundPolicyCause(s)
	return bounded
}

// durableDispatchCause is the adapter's typed failure as a cause that keeps
// no provider text (provider.DurableCause); false when there is none, and the
// unit then derives its cause from the Go error.
func durableDispatchCause(err error, failure *seam.TypedError) (seam.Cause, bool) {
	var typed seam.TypedError
	switch {
	case errors.As(err, &typed):
	case failure != nil:
		typed = *failure
	default:
		return seam.Cause{}, false
	}
	return provider.DurableCause(typed), true
}

// noteHTTPAttempt records the attempt's identity and decision on its unit. It
// replaces the "message: provider HTTP attempt" receipt and keeps its rules:
// everything a host can word goes through the same redact-and-bound rule as
// the cause message (the classifier's cause, the raw upstream request id, a
// transport_error status that embeds the cause); the rest are Gormlin
// constants or configured ids (config_revision, the binding ids,
// execution_mode, decision, the attempt counters).
func noteHTTPAttempt(unit *diag.Unit, job *dispatchJob, binding seam.BindingCoordinate, result seam.DispatchOutcome,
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
	_, loggedCause, _ := boundPolicyCause(cause)
	_, loggedRequestID, _ := boundPolicyCause(requestID)
	loggedStatus := status
	if text, ok := status.(string); ok {
		_, loggedStatus, _ = boundPolicyCause(text)
	}
	attrs := []any{
		"config_revision", job.op.configRevision.String(),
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
	for i := 0; i+1 < len(attrs); i += 2 {
		if key, ok := attrs[i].(string); ok {
			unit.Set(key, attrs[i+1])
		}
	}
}
