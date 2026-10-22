package websearch

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	searchInterval = time.Second
	maxQueueWait   = 15 * time.Second
)

var errQueueFull = errors.New("web search queue exceeds wait limit")

// rateGate coordinates every web_search call in this process. A reservation
// consumed by a cancelled caller is deliberately not reused: doing so could
// exceed Brave's sliding one-second window if the request had already started.
type rateGate struct {
	mu         sync.Mutex
	next       time.Time
	pauseUntil time.Time
}

var sharedGate rateGate

func (g *rateGate) wait(ctx context.Context) (time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	start := time.Now()
	g.mu.Lock()
	slot, err := g.reserve(start, start)
	g.mu.Unlock()
	if err != nil {
		return 0, err
	}
	for {
		if wait := time.Until(slot); wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return time.Since(start), ctx.Err()
			}
		}
		if err := ctx.Err(); err != nil {
			return time.Since(start), err
		}
		g.mu.Lock()
		if !g.pauseUntil.After(time.Now()) {
			g.mu.Unlock()
			return time.Since(start), nil
		}
		slot, err = g.reserve(time.Now(), start)
		g.mu.Unlock()
		if err != nil {
			return time.Since(start), err
		}
	}
}

func (g *rateGate) reserve(now, started time.Time) (time.Time, error) {
	slot := now
	if g.next.After(slot) {
		slot = g.next
	}
	if g.pauseUntil.After(slot) {
		slot = g.pauseUntil
	}
	if slot.Sub(started) > maxQueueWait {
		return time.Time{}, errQueueFull
	}
	g.next = slot.Add(searchInterval)
	return slot, nil
}

func (g *rateGate) pauseFor(delay time.Duration) {
	if delay <= 0 {
		return
	}
	g.mu.Lock()
	until := time.Now().Add(delay)
	if until.After(g.pauseUntil) {
		g.pauseUntil = until
	}
	if g.pauseUntil.After(g.next) {
		g.next = g.pauseUntil
	}
	g.mu.Unlock()
}
