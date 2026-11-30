package message

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"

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

// providerAttemptEnd settles one attempt's unit with its true end. Its
// outcome is the retry decision's: superseded for a retry (the cause is the
// actual HTTP failure) and cancelled when the wait was cancelled. When the
// loop stops on a failure an adapter attempt already wrote as a failure event,
// this unit fails too and names that event (diag SetCauseFrom), so the one
// failure pages once: the Recent problems ring folds this event into the
// adapter's row, and every sink still gets both. An adapter end that is not a
// failure event (a refusal) stays this unit's outcome of record and is never
// turned into a failure. When no adapter attempt ran, this unit is the record,
// failed with its own cause. A failure to deliver the answer downstream is this
// unit's own and always its outcome. The effect is always what this unit saw.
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
// it says nothing was sent, observed only when a host status came back, and
// unknown otherwise. Started true is not proof of a send: an adapter sets it
// once it is past its preflight, which can be before anything reaches the host
// (openaicompat sets it before message.started is emitted), and an adapter
// leaves it unset exactly when it cannot tell.
func (e *providerAttemptEnd) sendEffect() seam.EffectState {
	switch {
	case e.result.Started != nil && !*e.result.Started:
		return seam.EffectNone
	case e.failure.Status > 0:
		return seam.EffectObserved
	}
	if status, _ := observedHTTPIdentity(e.result); status != 0 {
		return seam.EffectObserved
	}
	return seam.EffectUnknown
}

// superseded ends a retried attempt: the cause is the failure that was retried.
// When the adapter attempt's own event is a row an operator sees (a timeout
// retried with the send unknown is WARN on both), this unit links it, so the
// one cause pages once; both keep their outcome, effect, level and cause.
func (e *providerAttemptEnd) superseded() {
	e.unit.SetOutcome(seam.UnitOutcomeSuperseded)
	e.unit.SetEffect(e.failureEffect())
	e.unit.SetCause(e.httpCause("retried"))
	e.unit.LinkCause(e.record.FailureRef())
}

// waitCancelled ends an attempt whose retry wait was cancelled: the failure it
// would have retried stays in the cause chain. deliveryErr is a failure to
// close the retry card or pass on the cancelled terminal; it is this unit's
// own, so the unit fails on it with the cancellation and the HTTP failure
// kept beneath it.
func (e *providerAttemptEnd) waitCancelled(waitErr, deliveryErr error) {
	e.err = errors.Join(waitErr, deliveryErr)
	c := e.httpCause("retry_wait_cancelled")
	c.Code, c.Source, c.Type = seam.CodeCancelled, "message.provider_retry", "retry_wait_cancelled"
	c.Detail = "The wait before the next provider attempt was cancelled; " + c.Detail
	e.unit.SetEffect(e.failureEffect())
	if deliveryErr == nil {
		// The held attempt kept its own failure; this unit's end is that same
		// failure with the wait cancelled, so it links that event.
		e.unit.SetCause(c)
		e.unit.LinkCause(e.record.FailureRef())
		return
	}
	e.deliveryErr = deliveryErr
	e.unit.SetOutcome(seam.UnitOutcomeFailed)
	e.unit.Set("outcome_of_record", "provider_attempt")
	d := e.deliveryCause()
	d.Chain = append(d.Chain, policyText(c.Source+":"+c.Type+": "+c.Detail))
	e.unit.SetCause(d)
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
	var inboxErr *inboxDispatchWriteError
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
	case errors.As(err, &inboxErr):
		// The owner's local write failed, whatever the adapter's independent
		// outcome. Keep its evidence and classify the local failure separately.
		e.unit.SetOutcome(seam.UnitOutcomeFailed)
		e.unit.Set("outcome_of_record", "provider_attempt")
		if e.result.TerminalEventType == seam.StreamMessageCompleted {
			e.unit.SetEffect(seam.EffectCommitted)
		} else {
			e.unit.SetEffect(e.sendEffect())
		}
		cause := e.inboxWriteCause(inboxErr)
		e.unit.SetCause(cause)
		if inboxErr.beforeSend {
			// EndAttempt records this exact callback failure. A post-send or
			// deferred settlement may be independent of the child's outcome.
			ref := e.record.FailureRef()
			if child := ref.Cause(); child.Source == cause.Source && child.Type == cause.Type {
				e.unit.LinkCause(ref)
			}
		}
	case completed:
		e.unit.SetEffect(seam.EffectCommitted)
	case e.record.AdapterRan():
		effect := e.sendEffect()
		if e.failure.Provider != "" {
			effect = e.failureEffect()
		}
		e.unit.SetEffect(effect)
		if ref := e.record.FailureRef(); !ref.IsZero() {
			// The adapter's event recorded the failure this pass ended on (retries
			// stopped, or none were possible): the pass failed on it too, keeps
			// its decision and effect, and names that event.
			e.unit.SetOutcome(seam.UnitOutcomeFailed)
			e.unit.SetCauseFrom(ref)
			break
		}
		// The adapter's own end was no failure an operator sees (a refusal, a
		// cancel): this pass ends the same way, keeping its decision.
		e.unit.SetOutcome(e.unpagedEnd(err))
		switch c, ok := durableDispatchCause(err, e.result.Failure); {
		case e.failure.Provider != "":
			e.unit.SetCause(e.httpCause("retries_stopped"))
		case err == nil:
			e.unit.SetCause(e.noErrorCause())
		case ok:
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
		// No adapter event: missing evidence is not proof of no send, so only
		// Started false is none and only a host status is observed.
		e.unit.SetEffect(e.sendEffect())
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
// unpagedEnd is the true end of a pass whose adapter attempt ran and wrote no
// failure event: cancelled for a Stop, refused when the provider or adapter
// declined, and the no-error outcome when nothing came back as an error.
func (e *providerAttemptEnd) unpagedEnd(err error) seam.UnitOutcome {
	switch {
	case err == nil:
		return e.noErrorOutcome()
	case errors.Is(err, context.Canceled) || e.result.TerminalEventType == seam.StreamMessageCancelled:
		return seam.UnitOutcomeCancelled
	}
	return seam.UnitOutcomeRefused
}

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

// inboxWriteCause names the owner's own local failure. If the dispatch also
// failed, keep its bounded independent cause without folding the two alerts.
func (e *providerAttemptEnd) inboxWriteCause(inboxErr *inboxDispatchWriteError) seam.Cause {
	c := seam.Cause{Source: "message.provider_attempt", Type: "inbox_write_failed",
		Phase: seam.PhaseCommit, Detail: inboxErr.Error()}
	if dc, ok := durableDispatchCause(inboxErr.dispatchErr, e.result.Failure); ok {
		c.Chain = append(c.Chain, policyText(dc.Source+":"+dc.Type+": "+dc.Detail))
	} else if inboxErr.dispatchErr != nil {
		c.Chain = append(c.Chain, policyText("dispatch_error_type="+typedCauseType(inboxErr.dispatchErr)))
	}
	return c
}

// deliveryCause is the downstream delivery failure, with the adapter's own
// end kept beneath it.
func (e *providerAttemptEnd) deliveryCause() seam.Cause {
	c := seam.Cause{Source: "message.provider_attempt", Type: "delivery_failed", Phase: seam.PhaseCommit,
		Detail: "The provider's answer could not be passed on to the conversation.",
		Chain:  []string{policyText(e.deliveryErr.Error())}}
	var inboxErr *inboxDispatchWriteError
	if errors.As(e.dispatchErr, &inboxErr) {
		inbox := e.inboxWriteCause(inboxErr)
		c.Chain = append(c.Chain, inbox.Type+": "+inbox.Detail)
		c.Chain = append(c.Chain, inbox.Chain...)
	} else if dc, ok := durableDispatchCause(e.dispatchErr, e.result.Failure); ok {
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
