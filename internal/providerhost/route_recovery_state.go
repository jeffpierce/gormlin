package providerhost

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
)

// Background recovery of an unchanged failure is bounded. After
// recoveryRetryBound consecutive failures of one route generation with one
// cause the route parks: the loop retries it every recoveryParkedRetry instead
// of every 10 s, so a dependency that appears later is still found. A changed
// row (a config edit, a new cause), a success, or a request that leases the
// route (foreground recovery) ends the park. The first failure and reaching
// the bound are WARN; repeats are DEBUG, and so are a repeat's own provider
// command failure logs (ProviderCommand.QuietRepeat).
const (
	recoveryRetryBound  = 8
	recoveryParkedRetry = 5 * time.Minute
)

// recoveryStreak is one route's run of identical recovery failures.
type recoveryStreak struct {
	generation int
	rowCause   string // the runtime's recorded unavailable cause
	cause      string // the failed attempt's cause
	failures   int
}

// recoveryNote is what one failed attempt reports to its log line.
type recoveryNote struct {
	failures int
	repeat   bool
	bound    bool
	retry    time.Duration
}

func (r *routeRecovery) recordRecoveryFailure(id string, row providerruntime.RouteUnavailable,
	cause, dependencyPath string, failure error) recoveryNote {
	if cause == "route_settings_invalid" {
		// Strict local validation cannot recover until this exact route target
		// changes. Keep the current observation without retrying identical bytes.
		r.invalid[id] = row.Generation
		delete(r.next, id)
		return recoveryNote{failures: 1}
	}
	if r.streaks == nil {
		r.streaks = map[string]recoveryStreak{}
	}
	streak := r.streaks[id]
	repeat := r.repeating(id, row) && streak.cause == cause
	if !repeat {
		streak = recoveryStreak{generation: row.Generation, rowCause: row.Cause, cause: cause}
	}
	streak.failures++
	r.streaks[id] = streak
	delay := r.backoff[id] * 2
	if delay < 250*time.Millisecond {
		delay = 250 * time.Millisecond
	}
	if delay > 10*time.Second {
		delay = 10 * time.Second
	}
	r.backoff[id] = delay
	note := recoveryNote{failures: streak.failures, repeat: repeat, retry: delay}
	if streak.failures >= recoveryRetryBound {
		note.retry, note.bound = recoveryParkedRetry, streak.failures == recoveryRetryBound
	}
	r.next[id] = time.Now().Add(note.retry)
	if dependencyPath == "" {
		return note
	}
	r.blocked[id] = recoveryDependency{path: dependencyPath, generation: row.Generation, cause: cause, err: failure}
	return note
}

// repeating reports whether row is the one this route's failure streak was
// recorded against. The caller holds r.mu.
func (r *routeRecovery) repeating(id string, row providerruntime.RouteUnavailable) bool {
	streak, ok := r.streaks[id]
	return ok && streak.failures > 0 && streak.generation == row.Generation && streak.rowCause == row.Cause
}

// releaseChangedStreak ends a streak, and any park, whose row has changed. The
// caller holds r.mu.
func (r *routeRecovery) releaseChangedStreak(id string, row providerruntime.RouteUnavailable) {
	if _, ok := r.streaks[id]; ok && !r.repeating(id, row) {
		delete(r.streaks, id)
		delete(r.next, id)
		delete(r.backoff, id)
	}
}

func (r *routeRecovery) logRecoveryFailure(id string, row providerruntime.RouteUnavailable, attemptID uint64,
	cause string, elapsed time.Duration, note recoveryNote) {
	args := []any{"module", "providerhost", "route_instance_id", id,
		"route_type_id", row.RouteTypeID, "generation", row.Generation, "command_id", row.CommandID,
		"recovery_attempt_id", attemptID, "cause", cause, "elapsed_ms", elapsed.Milliseconds(),
		"consecutive_failures", note.failures, "next_retry_ms", note.retry.Milliseconds()}
	if note.repeat {
		r.log.Debug("provider route recovery failed", append(args, "repeat", true)...)
	} else {
		// A first failed attempt is recovery in progress, not yet a defect: the
		// retry bound below is what raises the warning.
		r.log.Info("provider route recovery failed", append(args, "receipt", true)...)
	}
	if note.bound {
		r.log.Warn("provider route recovery retry bound reached", append(args, "effect", "the route stays unavailable and is retried only on route change, route use, or the parked retry", "retry_bound", recoveryRetryBound,
			"parked_retry_ms", recoveryParkedRetry.Milliseconds(), "resumes_on", "route_change,route_use,parked_retry")...)
	}
}
