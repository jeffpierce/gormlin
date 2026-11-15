package main

import (
	"context"
	"sync"
)

type browserSettlementOwners struct {
	mu      sync.Mutex
	workers int
	changed chan struct{}
}

// A canceled ordinary driver can still owe native fact settlement. That work
// must not block reversible PrepareClose, but its actual body (including final
// publication/logging) must return before application dependencies retire.
// Register before launching the worker; only the body's final defer releases.
func (b *browserWiring) retainBrowserSettlement() func() {
	s := &b.settlements
	s.mu.Lock()
	s.workers++
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			s.workers--
			if s.changed != nil {
				close(s.changed)
			}
			s.changed = make(chan struct{})
			s.mu.Unlock()
		})
	}
}

// Safe under b.mu: the dedicated body registry never calls back into browser
// state. Transitive children register before their parent's final release.
func (b *browserWiring) startBrowserSettlement(fn func()) {
	finish := b.retainBrowserSettlement()
	go func() { defer finish(); fn() }()
}

func (b *browserWiring) waitBrowserSettlements(ctx context.Context) error {
	s := &b.settlements
	for {
		s.mu.Lock()
		if s.changed == nil {
			s.changed = make(chan struct{})
		}
		idle, changed := s.workers == 0, s.changed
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
