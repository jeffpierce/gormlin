//go:build windows || darwin || linux

package cef

import (
	"context"
	"sync"
)

type shellObserverBodies struct {
	mu       sync.Mutex
	closed   bool
	sequence uint64
	owners   map[uint64]func()
	changed  chan struct{}
}

func (s *shellObserverBodies) retain(cancel func()) (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, false
	}
	if s.owners == nil {
		s.owners = make(map[uint64]func())
	}
	s.sequence++
	id := s.sequence
	s.owners[id] = cancel
	return func() {
		s.mu.Lock()
		delete(s.owners, id)
		if s.changed != nil {
			close(s.changed)
		}
		s.changed = make(chan struct{})
		s.mu.Unlock()
	}, true
}

// Permanent application teardown calls this after native retirement and
// before joining downstream route/repost/browser workers. Normal unsubscribe
// stays nonblocking, including cancellation from inside a callback itself.
func (h *Host) RetireShellObservers(ctx context.Context) error {
	if h == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s := &h.life.shellObservers
	s.mu.Lock()
	s.closed = true
	stops := make([]func(), 0, len(s.owners))
	for _, cancel := range s.owners {
		stops = append(stops, cancel)
	}
	s.mu.Unlock()
	for _, cancel := range stops {
		cancel()
	}
	for {
		s.mu.Lock()
		if s.changed == nil {
			s.changed = make(chan struct{})
		}
		idle, changed := len(s.owners) == 0, s.changed
		s.mu.Unlock()
		if idle {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
