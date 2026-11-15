package message

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type providerRouteKey struct {
	accountID seam.OpaqueID
	routeID   seam.OpaqueID
}

type providerPaceState struct {
	nextSlot           time.Time
	blockedUntil       time.Time
	failures           int
	lastStatus         int
	confirmedRateLimit bool
	lastCause          string
	// The evidence that set blockedUntil travels with it: blockedStatus and
	// blockedCause are the observation that scheduled the wait in force, and
	// delaySource names what set its length: retry_after (the provider's
	// bounded Retry-After) or backoff (Gormlin's exponential delay). A later
	// success, or a shorter failure that does not extend the schedule, never
	// relabels a wait that is still in force.
	blockedStatus int
	blockedCause  string
	delaySource   string
	retryAfter    *time.Duration
}

// providerPacer controls admission to future provider effects. It never
// repeats a request whose effect may already have happened.
type providerPacer struct {
	mu       sync.Mutex
	interval time.Duration
	routes   map[providerRouteKey]providerPaceState
	accounts map[seam.OpaqueID]*accountPaceState
	// waiting is the current-host presentation of operations held by this
	// pacer, read by the active-work projection. Entries live only for the
	// duration of one wait.
	waiting map[seam.OpaqueID]seam.ProviderRouteWait
}

// accountPaceState spaces request STARTS on one account. It deliberately does
// NOT hold an in-flight slot: concurrent requests on one account (parent and
// child agents, two chats, heartbeat plus chat, DAG workers) are normal work.
// The project lead's decision of 2026-09-24 removed the former one-request-per-account
// single-flight lock, which failed any second operation with account_busy
// after 15s and made same-account agent swarms impossible. Throttling is
// reactive: an observed 429/5xx cools the exact route (observe below).
type accountPaceState struct {
	nextSlot time.Time
	waiters  int
}

func newProviderPacer(interval time.Duration) *providerPacer {
	return &providerPacer{interval: interval, routes: make(map[providerRouteKey]providerPaceState),
		accounts: make(map[seam.OpaqueID]*accountPaceState), waiting: make(map[seam.OpaqueID]seam.ProviderRouteWait)}
}

func providerKey(binding seam.BindingCoordinate) providerRouteKey {
	return providerRouteKey{accountID: binding.AccountID, routeID: binding.RouteInstanceID}
}

// providerCooldown is one observe decision, reported in full so the log line
// names this observation's own delay separately from the binding schedule
// (until and the blocked* fields), which an earlier, longer one may still set.
type providerCooldown struct {
	status            int
	delay             time.Duration
	cause             string
	delaySource       string
	retryAfter        *time.Duration
	failures          int
	until             time.Time
	extended          bool
	blockedStatus     int
	blockedCause      string
	blockedSource     string
	blockedRetryAfter *time.Duration
}

func (p *providerPacer) observe(key providerRouteKey, result seam.DispatchOutcome, dispatchErr error) (int, time.Duration) {
	decision := p.observeCooldown(key, result, dispatchErr)
	return decision.status, decision.delay
}

func (p *providerPacer) observeCooldown(key providerRouteKey, result seam.DispatchOutcome, dispatchErr error) providerCooldown {
	if p == nil || key.accountID == "" || key.routeID == "" {
		return providerCooldown{}
	}
	status := outcome.ObservedInferenceHTTPFailure(result.Evidence)
	failure := result.Failure
	if failure == nil {
		var value seam.TypedError
		var pointer *seam.TypedError
		if errors.As(dispatchErr, &value) {
			failure = &value
		} else if errors.As(dispatchErr, &pointer) {
			failure = pointer
		}
	}
	inBand := outcome.GeminiInBandTransient(failure) && outcome.ObservedGeminiInBandResponse(result.Evidence)
	if inBand {
		status = 200
	} // Actual transport status; the typed failure carries the in-band class.
	// A Gemini in-band response must carry the matching outer-200 inference
	// evidence; contradictory or missing transport evidence is not silently
	// treated as an ordinary statusless rate limit.
	geminiInBandClaim := failure != nil && failure.UnderlyingCause.Source == "provider.gemini" && failure.UnderlyingCause.ProviderStatus == "200"
	typedRateLimit := failure != nil && failure.Code == seam.CodeRateLimited && (inBand || status == 0 && !geminiInBandClaim)
	typedServerError := inBand && failure.Code == seam.CodeProviderRejected
	p.mu.Lock()
	defer p.mu.Unlock()
	state := p.routes[key]
	if outcome.ObservedAccountQuotaHold(result.Evidence) {
		p.routes[key] = clearedPaceState(state, true, time.Now())
		return providerCooldown{status: status}
	}
	if !typedRateLimit && !typedServerError && status != 429 && (status < 500 || status > 599) {
		if dispatchErr == nil || status >= 400 && status < 500 {
			p.routes[key] = clearedPaceState(state, false, time.Now())
		}
		return providerCooldown{status: status}
	}
	if state.failures < 6 {
		state.failures++
	}
	state.lastStatus = status
	state.confirmedRateLimit = status == 429 && outcome.ObservedTemporaryRateLimit(result.Evidence)
	state.lastCause = "server_error"
	if typedRateLimit {
		state.lastCause = "typed_rate_limit"
		state.confirmedRateLimit = true
	}
	if typedServerError {
		state.lastCause = "gemini_in_band_server_error"
	}
	if status == 429 {
		state.lastCause = "unconfirmed_429"
		if state.confirmedRateLimit {
			state.lastCause = "qualified_temporary_rate_limit"
		}
	}
	delay := time.Second << (state.failures - 1)
	if delay > 30*time.Second {
		delay = 30 * time.Second
	}
	source := "backoff"
	var retryAfter *time.Duration
	if (typedRateLimit || typedServerError) && failure.UnderlyingCause.RetryAfterMS != nil {
		ms := *failure.UnderlyingCause.RetryAfterMS
		if ms >= 0 && ms <= int64((24*time.Hour)/time.Millisecond) {
			hint := time.Duration(ms) * time.Millisecond
			retryAfter = &hint
			if hint > delay {
				delay, source = hint, "retry_after"
			}
		}
	}
	for _, row := range result.Evidence {
		if row.ProviderStatus != fmt.Sprint(status) || row.RetryAfterMS == nil || *row.RetryAfterMS < 0 || *row.RetryAfterMS > int64((24*time.Hour)/time.Millisecond) {
			continue
		}
		hint := time.Duration(*row.RetryAfterMS) * time.Millisecond
		if retryAfter == nil || hint > *retryAfter {
			retryAfter = &hint
		}
		if hint > delay {
			delay, source = hint, "retry_after"
		}
	}
	until := time.Now().Add(delay)
	extended := until.After(state.blockedUntil)
	if extended {
		state.blockedUntil, state.blockedStatus, state.blockedCause = until, status, state.lastCause
		state.delaySource, state.retryAfter = source, retryAfter
	}
	p.routes[key] = state
	return providerCooldown{status: status, delay: delay, cause: state.lastCause, delaySource: source,
		retryAfter: retryAfter, failures: state.failures, until: state.blockedUntil, extended: extended,
		blockedStatus: state.blockedStatus, blockedCause: state.blockedCause,
		blockedSource: state.delaySource, blockedRetryAfter: state.retryAfter}
}

// clearedPaceState forgets the consecutive-failure evidence. The cooldown in
// force, with the evidence that set it, is released only by a quota hold
// (that account is parked by its own hold path instead) or once it has passed.
func clearedPaceState(state providerPaceState, releaseCooldown bool, now time.Time) providerPaceState {
	state.failures, state.lastStatus, state.confirmedRateLimit, state.lastCause = 0, 0, false, ""
	if releaseCooldown || !state.blockedUntil.After(now) {
		state.blockedUntil, state.blockedStatus, state.blockedCause = time.Time{}, 0, ""
		state.delaySource, state.retryAfter = "", nil
	}
	return state
}

// durationMS is a log value for an optional duration: -1 when absent.
func durationMS(value *time.Duration) int64 {
	if value == nil {
		return -1
	}
	return value.Milliseconds()
}

// observeProviderPace records the provider result against the exact route. A
// cooldown is a degradation of every later request on that route, so it is a
// WARN with the evidence that started it and the exact resume time.
func (a *Authority) observeProviderPace(key providerRouteKey, operationID seam.OpaqueID, result seam.DispatchOutcome, err error) bool {
	decision := a.requestPacer.observeCooldown(key, result, err)
	if decision.delay <= 0 {
		return false
	}
	// observed_* is this response's own evidence; blocked_* is the schedule in
	// force, which an earlier, longer cooldown may still own (schedule_extended
	// false). Waiting requests are labeled with the blocked_* evidence.
	a.log.Warn("message: provider route cooldown", "module", "message", "operation_id", operationID,
		"account_id", key.accountID, "route_instance_id", key.routeID,
		"provider_status", decision.status, "provider_cause", decision.cause,
		"observed_delay_ms", decision.delay.Milliseconds(), "observed_delay_source", decision.delaySource,
		"observed_retry_after_ms", durationMS(decision.retryAfter), "consecutive_failures", decision.failures,
		"schedule_extended", decision.extended, "blocked_until", decision.until.UTC().Format(time.RFC3339Nano),
		"blocked_status", decision.blockedStatus, "blocked_cause", decision.blockedCause,
		"blocked_delay_source", decision.blockedSource, "blocked_retry_after_ms", durationMS(decision.blockedRetryAfter),
		"decision_point", "provider_pace", "effect", "later requests on this account route wait; nothing is resent")
	return true
}
