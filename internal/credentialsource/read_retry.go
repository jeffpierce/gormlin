package credentialsource

import (
	"context"
	"time"
)

const (
	credentialReadInitialBackoff = 25 * time.Millisecond
	credentialReadMaximumBackoff = 400 * time.Millisecond
	credentialReadWarnAfter      = 400 * time.Millisecond
)

type credentialReadRetry struct {
	started  time.Time
	delay    time.Duration
	attempts int
	warned   bool
}

func newCredentialReadRetry(now time.Time) credentialReadRetry {
	return credentialReadRetry{started: now, delay: credentialReadInitialBackoff, attempts: 1}
}

// wait paces a retry until ctx ends. A prolonged file-share wait is warned once
// at 400 ms even when the current backoff interval is longer than the remaining
// time to that threshold. No path, value, or file content is logged.
func (r *credentialReadRetry) wait(ctx context.Context, cause string, warn bool) bool {
	if r == nil || ctx == nil {
		return false
	}
	remaining := r.delay
	for remaining > 0 {
		elapsed := time.Since(r.started)
		waitFor := remaining
		warnAtEnd := false
		untilWarn := credentialReadWarnAfter - elapsed
		if warn && !r.warned && untilWarn > 0 && untilWarn < waitFor {
			waitFor, warnAtEnd = untilWarn, true
		}
		timer := time.NewTimer(waitFor)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return false
		case <-timer.C:
			remaining -= waitFor
			if warnAtEnd {
				r.warned = true
				logger, sourceID := credentialReadLogTarget(ctx)
				args := []any{"module", "credential", "cause", cause,
					"attempts", r.attempts, "elapsed_ms", time.Since(r.started).Milliseconds()}
				if sourceID != "" {
					args = append(args, "source_id", sourceID)
				}
				logger.Warn("credential read retried", append(args, "effect", "the request was delayed by the retries")...)
			}
		}
	}
	r.attempts++
	if r.delay < credentialReadMaximumBackoff {
		r.delay *= 2
		if r.delay > credentialReadMaximumBackoff {
			r.delay = credentialReadMaximumBackoff
		}
	}
	return ctx.Err() == nil
}
