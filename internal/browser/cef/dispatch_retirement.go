//go:build windows || darwin || linux

package cef

import (
	"context"
	"sync"
)

// Ticket settlement publishes an effect result, not completion of the native
// dispatcher/cancellation callback's logging tail. This owner joins those
// actual bodies without adding a native-shutdown precondition or holding the
// dispatch queue lock across a wait.
type dispatchBodyOwners struct {
	mu      sync.Mutex
	pending int
	changed chan struct{}
}

func (d *dispatchBodyOwners) retain() func() {
	d.mu.Lock()
	d.pending++
	d.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			d.mu.Lock()
			d.pending--
			if d.changed != nil {
				close(d.changed)
			}
			d.changed = make(chan struct{})
			d.mu.Unlock()
		})
	}
}

// Call after native retirement and after all external/result producers stop
// entering Dispatch. A waiter deadline leaves every body owner in place.
func (h *Host) WaitDispatchRetired(ctx context.Context) error {
	if h == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if done := h.retirePlatformObservers(); done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	d := &h.life.dispatchBodies
	for {
		d.mu.Lock()
		if d.changed == nil {
			d.changed = make(chan struct{})
		}
		idle, changed := d.pending == 0, d.changed
		d.mu.Unlock()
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
