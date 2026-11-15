package jobfiles

import (
	"context"
	"sync"
)

// BaselineAttempt binds a selected target's pin to its original batch entry
// and its live placement-owner lease. The owner must retain the lease through
// write, projection/rebase and acknowledgement.
type BaselineAttempt struct {
	batch   *BaselineWatch
	id      string
	initial baselineEntry
	pin     *FinalizationPin
	lease   *OwnerOperationLease
}

func (a *BaselineAttempt) Pin() *FinalizationPin {
	if a == nil {
		return nil
	}
	return a.pin
}

// TryPromote never waits or performs I/O. It validates the original target
// observation, exact live owner lease, pending placement and sidecar state.
func (b *BaselineWatch) TryPromote(ctx context.Context, id string, lease *OwnerOperationLease) (attempt *BaselineAttempt, err error) {
	if b == nil || ctx == nil || lease == nil {
		return nil, ErrFinalizationClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	done := ctx.Done()
	cancellationCause := false
	// Registered before the lock defers so the context cause is read last.
	defer func() {
		if cancellationCause {
			err = ctx.Err()
			if err == nil {
				err = context.Canceled
			}
		}
	}()
	if !b.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer b.mu.Unlock()
	if b.closed || !b.published {
		return nil, ErrFinalizationClosed
	}
	e, ok := b.entries[id]
	if !ok {
		return nil, ErrFinalizationChanged
	}
	if !lease.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer lease.mu.Unlock()
	if lease.closed || lease.id != id || lease.store == nil || lease.store.rootAuthority != b.root || (b.selectedLease != nil && b.selectedLease != lease) {
		return nil, ErrFinalizationChanged
	}
	r := b.root
	if !r.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer r.mu.Unlock()
	select {
	case <-done:
		cancellationCause = true
		return nil, context.Canceled
	default:
	}
	if r.finalization[id] != e.watch || e.watch.exhausted || e.watch.revision != e.revision {
		return nil, ErrFinalizationChanged
	}
	if r.activeSidecars[id] != 0 {
		return nil, ErrFinalizationBusy
	}
	if r.uncertainWrites[id] != nil {
		return nil, ErrWriteUnconfirmed
	}
	if !rootAuthorities.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer rootAuthorities.Unlock()
	if rootAuthorities.byKey[r.key] != r || r.refs < 1 {
		return nil, ErrStoreClosed
	}
	r.refs++
	e.watch.refs++
	var once sync.Once
	p := &FinalizationPin{root: r, id: id, watch: e.watch, revision: e.revision, finish: func() { once.Do(func() { releaseRoot(r) }) }}
	return &BaselineAttempt{batch: b, id: id, initial: e, pin: p, lease: lease}, nil
}

// BaselineCommitGuard permits only pure in-memory owner projection. Commit
// atomically rebases that exact batch entry to the successful original pin.
type BaselineCommitGuard struct {
	attempt   *BaselineAttempt
	release   func()
	once      sync.Once
	committed bool
	released  bool
}

func (a *BaselineAttempt) TryCommit(ctx context.Context) (*BaselineCommitGuard, error) {
	if a == nil || ctx == nil {
		return nil, ErrFinalizationClosed
	}
	b := a.batch
	if !b.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	if b.closed || !b.published || b.entries[a.id] != a.initial {
		b.mu.Unlock()
		return nil, ErrFinalizationChanged
	}
	if !a.lease.mu.TryLock() {
		b.mu.Unlock()
		return nil, ErrFinalizationBusy
	}
	if a.lease.closed {
		a.lease.mu.Unlock()
		b.mu.Unlock()
		return nil, ErrFinalizationChanged
	}
	release, err := a.pin.TryCommit(ctx)
	if err != nil {
		a.lease.mu.Unlock()
		b.mu.Unlock()
		return nil, err
	}
	return &BaselineCommitGuard{attempt: a, release: release}, nil
}
func (g *BaselineCommitGuard) Commit() error {
	if g == nil || g.committed || g.released {
		return ErrFinalizationClosed
	}
	a := g.attempt
	a.batch.entries[a.id] = baselineEntry{a.pin.watch, a.pin.revision}
	g.committed = true
	return nil
}
func (g *BaselineCommitGuard) Release() {
	if g == nil {
		return
	}
	g.once.Do(func() { g.released = true; g.release(); g.attempt.lease.mu.Unlock(); g.attempt.batch.mu.Unlock() })
}

// BaselineUncertainGuard joins exact original-pin Sync and marker resolution
// to the same in-memory projection and baseline rebase under the root guard.
type BaselineUncertainGuard struct {
	attempt  *BaselineAttempt
	guard    *UncertainWriteGuard
	once     sync.Once
	resolved bool
}

func (a *BaselineAttempt) TryCommitUncertain(ctx context.Context, claim *UncertainWrite) (*BaselineUncertainGuard, error) {
	if a == nil || claim == nil || ctx == nil {
		return nil, ErrFinalizationClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	done := ctx.Done()
	b := a.batch
	if !b.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	if b.closed || !b.published || b.entries[a.id] != a.initial {
		b.mu.Unlock()
		return nil, ErrFinalizationChanged
	}
	if !a.lease.mu.TryLock() {
		b.mu.Unlock()
		return nil, ErrFinalizationBusy
	}
	if a.lease.closed {
		a.lease.mu.Unlock()
		b.mu.Unlock()
		return nil, ErrFinalizationChanged
	}
	// TryCommit can panic while preparing its stamp. No guard has escaped in
	// that case, so release the enclosing owner locks before propagating it.
	guard, err := func() (*UncertainWriteGuard, error) {
		defer func() {
			if value := recover(); value != nil {
				a.lease.mu.Unlock()
				b.mu.Unlock()
				panic(value)
			}
		}()
		return claim.tryCommit(done)
	}()
	if err != nil {
		a.lease.mu.Unlock()
		b.mu.Unlock()
		if err == context.Canceled {
			if cause := ctx.Err(); cause != nil {
				return nil, cause
			}
		}
		return nil, err
	}
	if claim.entry.originalPin != a.pin || claim.root != b.root || claim.entry.job.ID != a.id || claim.entry.watch != a.initial.watch {
		guard.Release()
		a.lease.mu.Unlock()
		b.mu.Unlock()
		return nil, ErrFinalizationChanged
	}
	return &BaselineUncertainGuard{attempt: a, guard: guard}, nil
}

// Resolve must follow successful pure projection. The returned cleanup must
// execute only after Release and all owner locks; mismatch remains unresolved.
func (g *BaselineUncertainGuard) Resolve() (func(), error) {
	if g == nil || g.resolved {
		return nil, ErrFinalizationClosed
	}
	cleanup, err := g.guard.Resolve()
	if err != nil {
		return nil, err
	}
	a := g.attempt
	a.batch.entries[a.id] = baselineEntry{a.initial.watch, a.initial.watch.revision}
	g.resolved = true
	return cleanup, nil
}
func (g *BaselineUncertainGuard) Release() {
	if g == nil {
		return
	}
	g.once.Do(func() { g.guard.Release(); g.attempt.lease.mu.Unlock(); g.attempt.batch.mu.Unlock() })
}
