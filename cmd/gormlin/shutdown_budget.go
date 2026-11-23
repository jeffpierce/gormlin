package main

import (
	"log/slog"
	"sync"
	"time"
)

// shutdownBudgetTotal is the one budget every wait of the window shutdown
// shares. A wait that can hang forever protects nothing the person can act on
// (gormlin:154); what is still unsettled when it runs out is settled by the next
// boot's interrupted-work pass.
const shutdownBudgetTotal = 5 * time.Second

// shutdownStepGrace is what a step that only closes things (no wait on another
// owner) may still take after the budget is spent, so a fast close is not
// skipped just because an earlier wait used the whole budget.
const shutdownStepGrace = 250 * time.Millisecond

// shutdownBudget is shared by shutdownOwners. A nil budget never expires; the
// drain helpers' tests use that to pin their wait-for-the-owner behavior.
type shutdownBudget struct {
	log      *slog.Logger
	started  time.Time
	deadline time.Time
	mu       sync.Mutex
	expired  []string
}

func newShutdownBudget(log *slog.Logger, total time.Duration) *shutdownBudget {
	now := time.Now()
	return &shutdownBudget{log: log, started: now, deadline: now.Add(total)}
}

func (b *shutdownBudget) remaining() time.Duration {
	if b == nil {
		return time.Hour
	}
	return max(time.Until(b.deadline), 0)
}

// wait blocks until done is closed or the shared budget runs out, polling tick
// (may be nil) every 100 ms meanwhile. It reports whether done was closed and
// records name in the expired list when it was not.
func (b *shutdownBudget) wait(name string, done <-chan struct{}, tick func()) bool {
	if b == nil {
		<-done
		return true
	}
	select {
	case <-done:
		return true
	default:
	}
	timer := time.NewTimer(b.remaining())
	defer timer.Stop()
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-done:
			return true
		case <-timer.C:
			select {
			case <-done:
				return true
			default:
			}
			b.mu.Lock()
			b.expired = append(b.expired, name)
			b.mu.Unlock()
			return false
		case <-poll.C:
			if tick != nil {
				tick()
			}
		}
	}
}

// step runs fn and logs "shutdown stage timing". With a budget the call is
// bounded: fn runs in its own goroutine, and a step still running when the
// budget (plus the grace for plain closes) ends is abandoned with a WARN; the
// process is about to exit, and its goroutine dies with it.
func (b *shutdownBudget) step(name string, fn func()) bool {
	started := time.Now()
	if b == nil {
		fn()
		return true
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		fn()
	}()
	ok := b.waitStep(name, finished)
	b.log.Info("shutdown stage timing", "module", "cli", "stage", name, "elapsed_ms", time.Since(started).Milliseconds(),
		"completed", ok, "budget_left_ms", b.remaining().Milliseconds())
	if !ok {
		b.log.Warn("shutdown step abandoned", "module", "cli", "stage", name, "budget_ms", shutdownBudgetTotal.Milliseconds(),
			"cause", "still_running_when_the_shutdown_budget_ended",
			"effect", "the shutdown continues and the process exits; the next boot settles anything unsettled as interrupted")
	}
	return ok
}

// stepErr is step for a function that returns an error. The error is only
// meaningful when ok is true; an abandoned step is reported by step itself.
func (b *shutdownBudget) stepErr(name string, fn func() error) (err error, ok bool) {
	result := make(chan error, 1)
	ok = b.step(name, func() { result <- fn() })
	if !ok {
		return nil, false
	}
	return <-result, true
}

func (b *shutdownBudget) waitStep(name string, done <-chan struct{}) bool {
	if b.remaining() > 0 {
		return b.wait(name, done, nil)
	}
	timer := time.NewTimer(shutdownStepGrace)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		b.mu.Lock()
		b.expired = append(b.expired, name)
		b.mu.Unlock()
		return false
	}
}

// timedOut lists the waits and steps that did not finish inside the budget.
func (b *shutdownBudget) timedOut() []string {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.expired...)
}
