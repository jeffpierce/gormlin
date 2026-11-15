//go:build windows || darwin || linux

package cef

import (
	"context"
	"sync"
)

// retainedObservation publishes a value and its next wake atomically. A wake is
// a broadcast, never the only copy of a completion or a resource owner.
type retainedObservation[T any] struct {
	mu      sync.Mutex
	value   T
	changed chan struct{}
}

func (r *retainedObservation[T]) observe() (T, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.changed == nil {
		r.changed = make(chan struct{})
	}
	return r.value, r.changed
}

func (r *retainedObservation[T]) update(fn func(*T)) {
	r.mu.Lock()
	fn(&r.value)
	if r.changed != nil {
		close(r.changed)
	}
	r.changed = make(chan struct{})
	r.mu.Unlock()
}

func waitObservation[T any](ctx context.Context, r *retainedObservation[T], ready func(T) bool) (T, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		value, wake := r.observe()
		if ready(value) {
			return value, nil
		}
		select {
		case <-wake:
		case <-ctx.Done():
			value, _ = r.observe()
			if ready(value) {
				return value, nil
			}
			return value, ctx.Err()
		}
	}
}
