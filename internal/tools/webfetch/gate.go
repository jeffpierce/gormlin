package webfetch

import (
	"context"
	"errors"
	"sync"
	"time"
)

var errQueueFull = errors.New("web_fetch queue is full")

// gate admits fetches: start times are spaced startInterval apart across the
// process, at most maxQueued calls may be waiting to start, and at most
// maxConcurrent run at once. A reservation consumed by a cancelled caller is
// not reused, so the spacing guarantee holds.
type gate struct {
	mu      sync.Mutex
	next    time.Time
	waiting int
	running chan struct{}
}

var sharedGate = newGate()

func newGate() *gate { return &gate{running: make(chan struct{}, maxConcurrent)} }

// acquire blocks until the fetch may start. waited is the queue time; depth
// is how many were waiting when this call joined. release must be called
// once after a nil error.
func (g *gate) acquire(ctx context.Context) (release func(), waited time.Duration, depth int, err error) {
	begin := time.Now()
	g.mu.Lock()
	if g.waiting >= maxQueued {
		depth = g.waiting
		g.mu.Unlock()
		return nil, 0, depth, errQueueFull
	}
	depth = g.waiting
	g.waiting++
	slot := begin
	if g.next.After(slot) {
		slot = g.next
	}
	g.next = slot.Add(startInterval)
	g.mu.Unlock()
	leave := func() {
		g.mu.Lock()
		g.waiting--
		g.mu.Unlock()
	}
	if wait := time.Until(slot); wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			leave()
			return nil, time.Since(begin), depth, ctx.Err()
		}
	}
	select {
	case g.running <- struct{}{}:
		leave()
		return func() { <-g.running }, time.Since(begin), depth, nil
	case <-ctx.Done():
		leave()
		return nil, time.Since(begin), depth, ctx.Err()
	}
}
