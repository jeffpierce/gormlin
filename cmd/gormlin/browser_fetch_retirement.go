package main

import (
	"context"
	"sync"
)

// Native ticket retirement does not prove the adapter's final event/logging
// work has returned. Registration precedes launch; final application teardown
// joins this owner after all external tool producers have settled.
type browserFetchPumps struct {
	mu      sync.Mutex
	count   int
	changed chan struct{}
}

func (p *browserFetchPumps) start() func() {
	p.mu.Lock()
	p.count++
	p.mu.Unlock()
	return func() {
		p.mu.Lock()
		p.count--
		if p.changed != nil {
			close(p.changed)
		}
		p.changed = make(chan struct{})
		p.mu.Unlock()
	}
}

func (p *browserFetchPumps) wait(ctx context.Context) error {
	for {
		p.mu.Lock()
		if p.changed == nil {
			p.changed = make(chan struct{})
		}
		idle, changed := p.count == 0, p.changed
		p.mu.Unlock()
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
