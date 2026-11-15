package jobfiles

import (
	"context"
	"sync"
)

// RootAuthorityLease retains one exact in-process root generation independently
// of the Store wrapper. It is not a job mutation or placement lock. Admission
// owners must bound their outstanding leases and retain/retry a busy release.
type RootAuthorityLease struct {
	mu             sync.Mutex
	root           *rootAuthority
	generation     string
	closed         bool
	kindOperations int  // protected by mu; each operation must close before its lease
	kindHandoff    bool // lease ownership is reserved for one operation handoff
}

// TryRetainRootAuthority performs no I/O or callbacks and never waits for the
// Store or root registry mutex. Busy and cancellation have no effect. The
// returned lease remains valid if this Store wrapper subsequently closes.
func (s *Store) TryRetainRootAuthority(ctx context.Context) (lease *RootAuthorityLease, err error) {
	if s == nil || ctx == nil {
		return nil, ErrStoreClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	done := ctx.Done()
	cancellationCause := false
	// Registered before lock defers: no context callback runs under a lock.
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
	if s.closed || s.rootAuthority == nil {
		return nil, ErrStoreClosed
	}
	if !rootAuthorities.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer rootAuthorities.Unlock()
	select {
	case <-done:
		cancellationCause = true
		return nil, context.Canceled
	default:
	}
	root := s.rootAuthority
	if rootAuthorities.byKey[root.key] != root || root.refs < 1 {
		return nil, ErrStoreClosed
	}
	root.refs++
	return &RootAuthorityLease{root: root, generation: root.generation}, nil
}

// Generation is the opaque generation captured at retention; it is not path
// identity and remains a historical value after TryClose succeeds.
func (l *RootAuthorityLease) Generation() string {
	if l == nil {
		return ""
	}
	return l.generation
}

// TryClose releases this exact hold without waiting. Busy leaves it live and
// must be retried outside kind/owner locks. Success is idempotent.
func (l *RootAuthorityLease) TryClose() error {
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
	if l.kindOperations != 0 {
		return ErrStoreBusy
	}
	if !rootAuthorities.TryLock() {
		return ErrFinalizationBusy
	}
	defer rootAuthorities.Unlock()
	root := l.root
	if root == nil || rootAuthorities.byKey[root.key] != root || root.refs < 1 {
		return ErrStoreClosed
	}
	root.refs--
	if root.refs == 0 {
		delete(rootAuthorities.byKey, root.key)
	}
	l.closed = true
	return nil
}
