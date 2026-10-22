package readhttp

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

const routeInterval = 250 * time.Millisecond

var ErrCoolingDown = errors.New("read-only provider route is cooling down")

type routeGate struct {
	mu         sync.Mutex
	next       time.Time
	pauseUntil time.Time
}

var routeGates sync.Map

// originKey joins reads to the same service even when callers give them
// different route labels. Explicit default ports and host case normalize to
// the same key; different hosts or ports retain independent queues.
func originKey(u *url.URL) (string, bool) {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", false
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port), true
}

func gateFor(origin string) *routeGate {
	if existing, ok := routeGates.Load(origin); ok {
		return existing.(*routeGate)
	}
	actual, _ := routeGates.LoadOrStore(origin, &routeGate{})
	return actual.(*routeGate)
}

func (g *routeGate) reserve(now time.Time, deadline time.Time) (time.Time, error) {
	slot := now
	if g.next.After(slot) {
		slot = g.next
	}
	if g.pauseUntil.After(slot) {
		slot = g.pauseUntil
	}
	if !deadline.IsZero() && !slot.Before(deadline) {
		return time.Time{}, ErrCoolingDown
	}
	g.next = slot.Add(routeInterval)
	return slot, nil
}

func (g *routeGate) wait(ctx context.Context) (time.Duration, error) {
	started := time.Now()
	g.mu.Lock()
	deadline, _ := ctx.Deadline()
	slot, err := g.reserve(started, deadline)
	g.mu.Unlock()
	if err != nil {
		return 0, err
	}
	for {
		if remaining := time.Until(slot); remaining > 0 {
			timer := time.NewTimer(remaining)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return time.Since(started), ctx.Err()
			}
		}
		if err := ctx.Err(); err != nil {
			return time.Since(started), err
		}
		g.mu.Lock()
		if !g.pauseUntil.After(time.Now()) {
			g.mu.Unlock()
			return time.Since(started), nil
		}
		slot, err = g.reserve(time.Now(), deadline)
		g.mu.Unlock()
		if err != nil {
			return time.Since(started), err
		}
	}
}

func (g *routeGate) pauseFor(delay time.Duration) {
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
