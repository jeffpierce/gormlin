package providerhost

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
)

// Background recovery of an unchanged failure is bounded. After
// recoveryRetryBound consecutive failures of one route generation with one
// cause the route parks: the loop retries it every recoveryParkedRetry instead
// of every 10 s, so a dependency that appears later is still found. A changed
// row (a config edit, a new cause), a success, or a request that leases the
// route (foreground recovery) ends the park. Each attempt is a try
// (diag.WithRetry): what fails under it is INFO, not ERROR. Each failed
// attempt is one INFO receipt written at every level (diag.LogRetried; a
// repeat says repeat=true) naming its failure (failure: its error and the last
// failure under it, such as a connection refused at the route's origin or a
// reply that said cloud is disabled); a repeat's own provider command failure
// logs are DEBUG (ProviderCommand.QuietRepeat). Reaching the bound adds the
// one WARN to that attempt's line, naming the streak's first failure
// (first_failure) and this one, written at every level like the retried lines
// (diag.LogRetryWarn); the recovered receipt after failures names the first
// too, written at every level. A failure that is not retried (route settings
// invalid) is a WARN. A route that waits for its saved executable makes no
// attempt until the file exists, so it never reaches the bound: starting that
// wait adds its one WARN, naming the path, and the receipt when it recovers is
// written at every level.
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
	first      slog.Attr // the streak's first failure (diag.Failure)
}

// recoveryNote is what one failed attempt reports to its log line.
type recoveryNote struct {
	failures int
	repeat   bool
	bound    bool
	retry    time.Duration
	failure  slog.Attr // this attempt's failure (diag.Failure)
	first    slog.Attr // the streak's first failure
	waiting  string    // the saved executable this route starts waiting for
}

func (r *routeRecovery) recordRecoveryFailure(id string, row providerruntime.RouteUnavailable,
	cause, dependencyPath string, failure error, named slog.Attr) recoveryNote {
	if cause == "route_settings_invalid" {
		// Strict local validation cannot recover until this exact route target
		// changes. Keep the current observation without retrying identical bytes.
		r.invalid[id] = row.Generation
		delete(r.next, id)
		return recoveryNote{failures: 1, failure: named}
	}
	if r.streaks == nil {
		r.streaks = map[string]recoveryStreak{}
	}
	streak := r.streaks[id]
	repeat := r.repeating(id, row) && streak.cause == cause
	if !repeat {
		streak = recoveryStreak{generation: row.Generation, rowCause: row.Cause, cause: cause, first: named}
		streak.first.Key = "first_failure"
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
	note := recoveryNote{failures: streak.failures, repeat: repeat, retry: delay, failure: named, first: streak.first}
	if streak.failures >= recoveryRetryBound {
		note.retry, note.bound = recoveryParkedRetry, streak.failures == recoveryRetryBound
	}
	r.next[id] = time.Now().Add(note.retry)
	if dependencyPath == "" {
		return note
	}
	if prior, ok := r.blocked[id]; !ok || prior.path != dependencyPath || prior.generation != row.Generation {
		note.waiting = dependencyPath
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
		"consecutive_failures", note.failures, "next_retry_ms", note.retry.Milliseconds(), note.failure}
	switch {
	case note.repeat:
		diag.LogRetried(r.log, "provider route recovery failed", append(args, "receipt", true, "repeat", true)...)
	case cause == "route_settings_invalid":
		// Not tried again until the route changes (recordRecoveryFailure): the
		// one line for this failure.
		r.log.Warn("provider route recovery failed", append(args, "receipt", true,
			"effect", "the route stays unavailable and is not retried until its settings change")...)
	default:
		// A first failed attempt is recovery in progress, not yet a defect: the
		// retry bound below is what raises the warning.
		diag.LogRetried(r.log, "provider route recovery failed", append(args, "receipt", true)...)
	}
	// The one WARN of a retried route is written besides that attempt's line.
	if note.waiting != "" {
		// The loop looks for the file instead of trying the route again
		// (route_recovery_loop.go), so the retry bound below is never reached.
		diag.LogRetryWarn(r.log, "provider route recovery waiting for its executable", append(args, "receipt", true,
			"executable_path", note.waiting, "recheck_ms", recoveryDependencyRecheck.Milliseconds(),
			"effect", "the route stays unavailable until this executable exists; recovery looks for it every 10 s and when the route is used or changed")...)
	}
	if note.bound {
		diag.LogRetryWarn(r.log, "provider route recovery retry bound reached", append(args, note.first, "effect", "the route stays unavailable and is retried only on route change, route use, or the parked retry", "retry_bound", recoveryRetryBound,
			"parked_retry_ms", recoveryParkedRetry.Milliseconds(), "resumes_on", "route_change,route_use,parked_retry")...)
	}
}

// logRecovered writes the recovered receipt. After failed attempts, a wait
// for the route's executable (waited, its path) or a failure under this
// attempt, it names the first failure and is written at every level
// (diag.LogDurable), so the cause of a failure that was retried until it
// cleared reaches the retained log.
func (r *routeRecovery) logRecovered(id string, row providerruntime.RouteUnavailable, attemptID uint64,
	elapsed time.Duration, priorFailures int, first slog.Attr, waited string, try *diag.RetryScope) {
	args := []any{"module", "providerhost", "route_instance_id", id,
		"route_type_id", row.RouteTypeID, "generation", row.Generation, "command_id", row.CommandID,
		"recovery_attempt_id", attemptID, "elapsed_ms", elapsed.Milliseconds(), "prior_failures", priorFailures}
	if waited != "" {
		args = append(args, "waited_for_executable", waited)
	}
	if priorFailures == 0 && waited == "" {
		if !try.Failed() {
			r.log.Info("provider route recovered", args...)
			return
		}
		first = diag.Failure("first_failure", try, nil)
	}
	diag.LogDurable(r.log, "provider route recovered", append(args, "receipt", true, first)...)
}
