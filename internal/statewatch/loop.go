package statewatch

import (
	"context"
	"time"
)

// Loop is the shape of an event-driven service: one pass at start, then a
// pass only when Wake is raised or when the moment the last pass asked for
// arrives. With nothing changing and nothing due, it does nothing.
type Loop struct {
	// Wake is raised when the state the pass reads may have changed.
	Wake <-chan struct{}
	// Gap is the least time between two passes that wakes started: a burst
	// of wakes inside it becomes one pass at its end. Zero runs each at once.
	Gap time.Duration
	// Pass does the work and returns the next moment it must run without a
	// wake (a due time, a retry); the zero time means none.
	Pass func(now time.Time) time.Time
	// Retry is used when Pass asks for a moment that is not after its own
	// start, so a pass that still has work due never spins. Default 1s.
	Retry time.Duration
}

// Run runs the loop until ctx ends.
func (l Loop) Run(ctx context.Context) {
	retry := l.Retry
	if retry <= 0 {
		retry = time.Second
	}
	var due, gap Alarm
	defer due.Stop()
	defer gap.Stop()
	pass := func() time.Time {
		started := time.Now()
		next := l.Pass(started)
		switch {
		case next.IsZero():
			due.Stop()
		case !next.After(started):
			due.At(started.Add(retry))
		default:
			due.At(next)
		}
		return started
	}
	last := pass()
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.Wake:
			if wait := l.Gap - time.Since(last); l.Gap > 0 && wait > 0 {
				if _, armed := gap.Armed(); !armed {
					gap.After(wait)
				}
				continue
			}
		case <-due.C():
			due.Fired()
		case <-gap.C():
			gap.Fired()
		}
		if ctx.Err() != nil {
			return
		}
		gap.Stop()
		last = pass()
	}
}

// Backoff is a retry delay that doubles from First up to Max while failures
// repeat, and starts over after a success.
type Backoff struct {
	First, Max time.Duration
	current    time.Duration
}

// Next returns the delay before the next retry.
func (b *Backoff) Next() time.Duration {
	if b.current == 0 {
		b.current = b.First
	} else if b.current *= 2; b.current > b.Max {
		b.current = b.Max
	}
	return b.current
}

// Reset starts over after a success.
func (b *Backoff) Reset() { b.current = 0 }
