package toolface

import (
	"context"
	"errors"
	"sync"
)

// The existing shared face owner retains every admitted call across a
// reversible application close. Cancelling a waiter never releases its owner.
func (p *FacePermissions) beginCall(parent context.Context) (context.Context, func(), error) {
	p.mu.Lock()
	if p.closing {
		p.mu.Unlock()
		return nil, nil, errors.New("the application is closing; this face call was not run")
	}
	if p.calls == nil {
		p.calls = make(map[uint64]context.CancelFunc)
		p.callsChanged = make(chan struct{})
	}
	p.nextCall++
	id := p.nextCall
	ctx, cancel := context.WithCancel(parent)
	p.calls[id] = cancel
	p.mu.Unlock()
	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			cancel()
			p.mu.Lock()
			delete(p.calls, id)
			close(p.callsChanged)
			p.callsChanged = make(chan struct{})
			p.mu.Unlock()
		})
	}, nil
}
func (p *FacePermissions) SuspendForClose() {
	p.mu.Lock()
	p.closing = true
	cancels := make([]context.CancelFunc, 0, len(p.calls))
	for _, cancel := range p.calls {
		cancels = append(cancels, cancel)
	}
	p.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}
func (p *FacePermissions) WaitForClose(ctx context.Context) error {
	for {
		p.mu.RLock()
		idle := len(p.calls) == 0
		changed := p.callsChanged
		p.mu.RUnlock()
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
