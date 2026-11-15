package jobfiles

import (
	"context"
	"sync"
)

// StoreUseLease retains this exact open wrapper, not merely its root. The
// owner must hold it while callbacks may still call that wrapper.
type StoreUseLease struct {
	mu     sync.Mutex
	store  *Store
	closed bool
}

func (s *Store) TryRetainStoreUse(ctx context.Context) (lease *StoreUseLease, err error) {
	if s == nil || ctx == nil {
		return nil, ErrStoreClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	done := ctx.Done()
	cancellationCause := false
	defer func() {
		if cancellationCause {
			err = ctx.Err()
			if err == nil {
				err = context.Canceled
			}
		}
	}()
	if !s.lifeMu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer s.lifeMu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	select {
	case <-done:
		cancellationCause = true
		return nil, context.Canceled
	default:
	}
	s.uses++
	return &StoreUseLease{store: s}, nil
}
func (l *StoreUseLease) TryRelease() error {
	if l == nil {
		return nil
	}
	if !l.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	if !l.store.lifeMu.TryLock() {
		return ErrFinalizationBusy
	}
	l.store.uses--
	l.store.lifeMu.Unlock()
	l.closed = true
	return nil
}

// Release is for failed registration rollback outside owner locks.
func (l *StoreUseLease) Release() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.store.lifeMu.Lock()
	l.store.uses--
	l.store.lifeMu.Unlock()
	l.closed = true
}
