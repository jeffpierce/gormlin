package workexecution

import (
	"sync"
	"time"
)

// retryBook holds the retries a failed step armed for a known time: the pass itself (its enrollment list or
// configuration read failed), the inbox activation, and the job-result recovery (a result was held or its
// parent could not be read). Each doubles from two seconds to maxBackoff while its step keeps failing and is
// disarmed when the step succeeds. Nothing here repeats on its own: a retry fires once, at its time.
type retryBook struct {
	mu                    sync.Mutex
	work, inbox, recovery retryState
	// configFailed is set while the last configuration read failed. A failed read on a jobs or recovery
	// pass arms only the recovery retry, which the failing wait does not watch (passWorked), so the wait
	// keeps this mark until a read comes back clean.
	configFailed bool
}

// configRead records how a pass's configuration read came back.
func (r *retryBook) configRead(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.configFailed = err != nil
}

// configFailing reports whether the last configuration read failed.
func (r *retryBook) configFailing() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.configFailed
}

func (r *retryBook) slot(steps owed) []*retryState {
	var out []*retryState
	if steps.work {
		out = append(out, &r.work)
	}
	if steps.inbox {
		out = append(out, &r.inbox)
	}
	if steps.recovery || steps.jobs {
		out = append(out, &r.recovery)
	}
	return out
}

// arm schedules one retry of steps, each at its next backoff, and returns the longest delay armed.
func (r *retryBook) arm(steps owed) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	var longest time.Duration
	for _, s := range r.slot(steps) {
		if !s.until.IsZero() && s.until.After(time.Now()) {
			longest = max(longest, s.delay) // already armed for this failure
			continue
		}
		*s = nextRetry(*s)
		longest = max(longest, s.delay)
	}
	return longest
}

// nextRetry doubles a retry's delay from two seconds up to maxBackoff and arms it from now.
func nextRetry(old retryState) retryState {
	delay := old.delay * 2
	if delay <= 0 {
		delay = 2 * time.Second
	}
	if delay > maxBackoff {
		delay = maxBackoff
	}
	return retryState{delay: delay, until: time.Now().Add(delay)}
}

// disarm forgets the retries of steps that succeeded, so the next failure starts from the shortest delay.
func (r *retryBook) disarm(steps owed) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.slot(steps) {
		*s = retryState{}
	}
}

// failing reports whether a retry of steps still carries a backoff: a step that failed has not worked since.
func (r *retryBook) failing(steps owed) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.slot(steps) {
		if s.delay > 0 {
			return true
		}
	}
	return false
}

// next is the earliest armed retry, or zero.
func (r *retryBook) next() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	var at time.Time
	for _, s := range []retryState{r.work, r.inbox, r.recovery} {
		if !s.until.IsZero() && (at.IsZero() || s.until.Before(at)) {
			at = s.until
		}
	}
	return at
}

// due returns the steps whose retry time has come and stops their timers. Their delays are kept, so a
// repeated failure waits longer.
func (r *retryBook) due(now time.Time) owed {
	r.mu.Lock()
	defer r.mu.Unlock()
	var steps owed
	if !r.work.until.IsZero() && !r.work.until.After(now) {
		steps.work, r.work.until = true, time.Time{}
	}
	if !r.inbox.until.IsZero() && !r.inbox.until.After(now) {
		steps.inbox, r.inbox.until = true, time.Time{}
	}
	if !r.recovery.until.IsZero() && !r.recovery.until.After(now) {
		steps.recovery, r.recovery.until = true, time.Time{}
	}
	return steps
}
