package main

import (
	"context"
	"errors"
	"sync"
)

// Caller holds b.mu. This is a memory-only final mutation guard, shared with
// the reversible fence. Fact settlement and native cleanup do not use it.
func (b *browserWiring) admitOrdinaryMutationLocked(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if b.workClosing || b.shuttingDown {
		return errors.New("browser ordinary work is closing")
	}
	return nil
}

func (b *browserWiring) retainOrdinaryWork(ctx context.Context) (func(), error) {
	_, finish, err := b.beginOrdinaryWork(ctx)
	return finish, err
}

func (b *browserWiring) beginOrdinaryWork(ctx context.Context) (context.Context, func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.beginOrdinaryWorkLocked(ctx)
}

// Capture at the source observation, before scheduling a producer. The caller
// holds b.mu; finish runs after unlock and after the complete producer body.
func (b *browserWiring) beginOrdinaryWorkLocked(ctx context.Context) (context.Context, func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := b.admitOrdinaryMutationLocked(ctx); err != nil {
		return nil, nil, err
	}
	if b.workContext == nil {
		b.workContext, b.workCancel = context.WithCancel(context.Background())
	}
	work, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(b.workContext, cancel)
	b.workProducers++
	var once sync.Once
	return work, func() {
		once.Do(func() {
			stop()
			cancel()
			b.mu.Lock()
			b.workProducers--
			if b.workChanged != nil {
				close(b.workChanged)
			}
			b.workChanged = make(chan struct{})
			b.mu.Unlock()
		})
	}, nil
}

func (b *browserWiring) fenceOrdinaryWork() {
	b.mu.Lock()
	b.workClosing = true
	if b.workCancel != nil {
		b.workCancel()
	}
	b.mu.Unlock()
}
func (b *browserWiring) waitOrdinaryWork(ctx context.Context) error {
	for {
		b.mu.Lock()
		if b.workChanged == nil {
			b.workChanged = make(chan struct{})
		}
		idle, changed := b.workProducers == 0, b.workChanged
		b.mu.Unlock()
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
func (b *browserWiring) resumeOrdinaryWork() {
	b.mu.Lock()
	b.workClosing = false
	b.workContext = nil
	b.workCancel = nil
	b.mu.Unlock()
	b.libraryEventMu.Lock()
	pending := b.libraryEventPending
	b.libraryEventMu.Unlock()
	if pending {
		b.queueLibraryEventSave()
	}
}
