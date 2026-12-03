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
	starts  uint64 // fetches admitted since process start
	running chan struct{}
}

// counters reads the admitted total, the loading count and the queue depth.
func (g *gate) counters() (starts uint64, running, waiting int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.starts, len(g.running), g.waiting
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
	g.mu.Unlock()
	leave := func() {
		g.mu.Lock()
		g.waiting--
		g.mu.Unlock()
	}
	// Take a running slot first, then reserve the start time, so a burst of
	// waiters released together cannot start inside the same interval.
	select {
	case g.running <- struct{}{}:
	case <-ctx.Done():
		leave()
		return nil, time.Since(begin), depth, ctx.Err()
	}
	g.mu.Lock()
	slot := time.Now()
	if g.next.After(slot) {
		slot = g.next
	}
	g.next = slot.Add(startInterval)
	g.mu.Unlock()
	if wait := time.Until(slot); wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			<-g.running
			leave()
			return nil, time.Since(begin), depth, ctx.Err()
		}
	}
	g.mu.Lock()
	g.waiting--
	g.starts++
	g.mu.Unlock()
	return func() { <-g.running }, time.Since(begin), depth, nil
}
