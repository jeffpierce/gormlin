package readhttp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// module names this package's events, as its log lines always have.
const module seam.ModuleName = "provider.readhttp"

// UnitKindAttempt is the unit_kind of one read-only GET on the wire.
const UnitKindAttempt = "provider.read.attempt"

// read is one Do call: the shared budget, client and origin every attempt uses.
type read struct {
	ctx     context.Context
	client  *http.Client
	request *http.Request
	route   string
	origin  string
	gate    *routeGate
	// trace ties this call's attempts together when the caller's ctx carries
	// no unit to inherit one from.
	trace                   seam.OpaqueID
	failureReportedByCaller bool
	// last is the latest attempt's unit, for the reference a failed Do
	// returns (failure_ref.go).
	last *diag.Unit
	// superseded counts the attempts retried after a failure; retried is the
	// first one's cause, which every later attempt names (retried_cause).
	superseded int
	retried    seam.Cause
}

// attempt is one GET: it waits for the origin's pace slot, sends, and settles
// the attempt, backoff included, before its event is written; the final
// answer's event waits until the caller has read and closed its body. retry is true
// only when the backoff ran to completion and another attempt may go out.
//
// A GET is read-only, so an attempt's effect is observed (an answer arrived)
// or none (nothing came back); it is never unknown.
func (r *read) attempt(n int) (response *http.Response, retry bool, err error) {
	ctx, unit := diag.StartUnit(r.ctx, nil, diag.UnitSpec{Kind: UnitKindAttempt, Module: module, TraceID: r.trace,
		FailureReportedByCaller: r.failureReportedByCaller})
	r.last = unit
	held := false
	defer func() {
		if !held {
			unit.End(&err)
		}
	}()
	// hand returns the final answer to the caller: its event waits for the
	// body to be read and closed (attempt_body.go).
	hand := func() (*http.Response, bool, error) {
		if r.superseded > 0 && !retryStatus(response.StatusCode) {
			// Answered after a failure that was retried: the retried cause goes
			// to the retained log at every level, never a problem row.
			unit.MarkDurable()
		}
		if response.Body != nil {
			holdUntilClose(r.ctx, unit, response, r.route)
			held = true
		}
		return response, false, nil
	}
	unit.Set("route", r.route)
	unit.Set("origin", r.origin)
	unit.Set("attempt", n)
	unit.Set("max_attempts", maxAttempts)
	if r.superseded > 0 {
		unit.Set("retried_attempts", r.superseded)
		unit.Set("retried_cause", r.retried.Type+": "+r.retried.Detail)
	}

	stopQueue := unit.Stage("queue")
	_, err = r.gate.wait(ctx)
	stopQueue()
	if err != nil {
		unit.SetEffect(seam.EffectNone)
		if errors.Is(err, ErrCoolingDown) {
			// The origin asked us to wait past this call's budget; nothing was sent.
			unit.SetOutcome(seam.UnitOutcomeHeld)
		}
		return nil, false, err
	}

	stopSend := unit.Stage("send")
	response, sendErr := r.client.Do(r.request.Clone(ctx))
	stopSend()
	if sendErr != nil {
		unit.SetEffect(seam.EffectNone)
		// The origin (scheme://host:port, never a path or query) goes with the
		// cause, so a retrying owner that names this failure says where.
		cause := transportCause(r.route, sendErr)
		cause.Chain = append(cause.Chain, "origin="+r.origin)
		unit.SetCause(cause)
		// Keep the connection error under ErrTransport so a caller can tell a
		// refused or unresolvable connection from one that failed after the
		// request was written.
		err = ollamalocal.Check(r.origin, fmt.Errorf("%w: %w", ErrTransport, sendErr))
		// While Ollama is not running another send now changes nothing: the
		// read is made again when it answers.
		if !ollamalocal.Is(err) && r.ctx.Err() == nil && r.backoff(unit, n, retryDelay(n)) {
			r.noteSuperseded(cause)
			return nil, true, err
		}
		if ctxErr := r.ctx.Err(); ctxErr != nil {
			// The budget ended (before or during backoff): the caller sees the
			// context error, and the event keeps the connection error under it.
			return nil, false, fmt.Errorf("%w: %w", ctxErr, err)
		}
		return nil, false, err
	}
	unit.SetEffect(seam.EffectObserved)
	unit.Set("status", response.StatusCode)
	if !retryStatus(response.StatusCode) {
		return hand()
	}

	status := response.StatusCode
	delay := retryDelay(n)
	providerDelay := parseRetryAfter(response.Header.Get("Retry-After"))
	serverError := status >= 500 && status <= 599
	if providerDelay > delay && (status == http.StatusTooManyRequests || serverError) {
		delay = providerDelay
	}
	if status == http.StatusTooManyRequests || (serverError && providerDelay > 0) {
		r.gate.pauseFor(delay)
		unit.Set("origin_paused_ms", delay.Milliseconds())
	}
	statusCause := seam.Cause{Source: "provider.http", Type: "retryable_status",
		Phase: seam.PhaseProvider, Retryability: seam.RetrySafeAfterBackoff, Detail: "HTTP " + strconv.Itoa(status) + " from " + r.route}
	if n == maxAttempts || !fitsBudget(r.ctx, delay) {
		// Out of attempts or budget: the caller maps this status. The attempt
		// itself ended on a provider-side failure, or a refusal for a 429.
		unit.SetOutcome(seam.UnitOutcomeFailed)
		if status == http.StatusTooManyRequests {
			statusCause.Type = "rate_limited"
			unit.SetOutcome(seam.UnitOutcomeRefused)
		}
		unit.SetCause(statusCause)
		unit.Set("retries_exhausted", true)
		return hand()
	}
	if response.Body != nil {
		response.Body.Close()
	}
	unit.SetCause(statusCause)
	if !r.backoffWait(unit, delay) {
		err = r.ctx.Err()
		return nil, false, err
	}
	r.noteSuperseded(statusCause)
	return nil, true, nil
}

// noteSuperseded counts an attempt retried after a failure and keeps the
// first one's cause.
func (r *read) noteSuperseded(cause seam.Cause) {
	if r.superseded == 0 {
		r.retried = cause
	}
	r.superseded++
}

// backoff settles an attempt whose send failed: it is superseded when another
// attempt fits the budget and the wait completes, and failed otherwise.
func (r *read) backoff(unit *diag.Unit, n int, delay time.Duration) bool {
	if n == maxAttempts || !fitsBudget(r.ctx, delay) {
		return false
	}
	return r.backoffWait(unit, delay)
}

// backoffWait waits before the next attempt. It reports false when the budget
// ended first; the caller then returns the budget's error, which the unit
// records as cancelled or timed out. An attempt the next one supersedes is a
// failure this read tries again: INFO with will_retry=true and its cause,
// written at every level (MarkDurable), so no retried attempt's cause is
// left out of the retained log.
func (r *read) backoffWait(unit *diag.Unit, delay time.Duration) bool {
	unit.Set("backoff_ms", delay.Milliseconds())
	stop := unit.Stage("backoff")
	ok := waitBackoff(r.ctx, delay)
	stop()
	if ok {
		unit.SetOutcome(seam.UnitOutcomeSuperseded)
		unit.Set(diag.KeyWillRetry, true)
		unit.MarkDurable()
	}
	return ok
}
