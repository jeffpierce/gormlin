package jobfiles

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Sync confirms the original exact attempt; mismatch, missing file, changed
// revision and sidecar uncertainty remain held and are never treated as no-op.
func (p *UncertainWrite) Sync(ctx context.Context, s *Store) error {
	if p == nil || s == nil || ctx == nil {
		return ErrFinalizationClosed
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.root != s.rootAuthority {
		return ErrFinalizationClosed
	}
	p.verified = false
	if err := p.validate(); err != nil {
		return err
	}
	ok, err := s.ConfirmRetainedReplacement(ctx, p.entry.job, p.entry.home == ArchiveFolder)
	if err != nil {
		return err
	}
	if !ok {
		return ErrWriteUnconfirmed
	}
	if err = p.validate(); err != nil {
		return err
	}
	p.verified = true
	return nil
}

func (p *UncertainWrite) validate() error {
	p.root.mu.Lock()
	defer p.root.mu.Unlock()
	return p.validateLocked()
}

func (p *UncertainWrite) validateLocked() error {
	e := p.entry
	if e.inFlight {
		return ErrFinalizationBusy
	}
	if p.root.uncertainWrites[e.job.ID] != e || p.root.finalization[e.job.ID] != e.watch || e.watch.exhausted || e.watch.revision != e.revision {
		return ErrFinalizationChanged
	}
	if p.root.activeSidecars[e.job.ID] != 0 {
		return ErrFinalizationBusy
	}
	return nil
}

// UncertainWriteGuard is a short root guard. Project pure memory first, call
// Resolve only after projection succeeds, then release this guard and owner
// locks before invoking the returned cleanup.
type UncertainWriteGuard struct {
	claim        *UncertainWrite
	nextEpoch    string
	nextRevision uint64
	resolved     bool
	released     bool
	once         sync.Once
}

func (p *UncertainWrite) TryCommit(ctx context.Context) (*UncertainWriteGuard, error) {
	if p == nil || ctx == nil {
		return nil, ErrFinalizationClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	done := ctx.Done()
	guard, err := p.tryCommit(done)
	if err == context.Canceled {
		if cause := ctx.Err(); cause != nil {
			return nil, cause
		}
	}
	return guard, err
}

// tryCommit invokes no caller-owned context methods; enclosing owners can
// release their locks before resolving the exact cancellation cause.
func (p *UncertainWrite) tryCommit(done <-chan struct{}) (*UncertainWriteGuard, error) {
	if !p.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	if p.closed {
		p.mu.Unlock()
		return nil, ErrFinalizationClosed
	}
	if !p.verified {
		p.mu.Unlock()
		return nil, ErrWriteUnconfirmed
	}
	if !p.root.mu.TryLock() {
		p.mu.Unlock()
		return nil, ErrFinalizationBusy
	}
	select {
	case <-done:
		p.root.mu.Unlock()
		p.mu.Unlock()
		return nil, context.Canceled
	default:
	}
	if err := p.validateLocked(); err != nil {
		p.root.mu.Unlock()
		p.mu.Unlock()
		return nil, err
	}
	// Prepare the only fallible transition before returning a guard: callers
	// may project memory as soon as TryCommit succeeds. A mint panic leaves
	// the exact marker untouched and releases both locks before propagation.
	nextEpoch, nextRevision := p.root.retainedEpoch, p.root.retainedRevision+1
	if p.root.retainedRevision == ^uint64(0) {
		func() {
			defer func() {
				if value := recover(); value != nil {
					p.root.mu.Unlock()
					p.mu.Unlock()
					panic(value)
				}
			}()
			nextEpoch, nextRevision = string(seam.NewOpaqueID()), 1
		}()
	}
	return &UncertainWriteGuard{claim: p, nextEpoch: nextEpoch, nextRevision: nextRevision}, nil
}

// Resolve removes the marker only while its guard is held. The returned
// cleanup releases the marker's root hold after all outer locks are dropped.
func (g *UncertainWriteGuard) Resolve() (func(), error) {
	if g == nil || g.claim == nil || g.resolved || g.released {
		return nil, ErrFinalizationClosed
	}
	p := g.claim
	if err := p.validateLocked(); err != nil {
		return nil, err
	}
	delete(p.root.uncertainWrites, p.entry.job.ID)
	if p.entry.watch.revision == ^uint64(0) {
		p.entry.watch.exhausted = true
	} else {
		p.entry.watch.revision++
	}
	dropUncertainWatchLocked(p.root, p.entry.job.ID, p.entry.watch)
	if p.entry.control != nil {
		p.entry.control.release()
	}
	p.root.retainedEpoch, p.root.retainedRevision = g.nextEpoch, g.nextRevision
	g.resolved = true
	var once sync.Once
	originalPin := p.entry.originalPin
	return func() { once.Do(func() { releaseRoot(p.root); originalPin.finishRequestedClose() }) }, nil
}

func (g *UncertainWriteGuard) Release() {
	if g == nil || g.claim == nil {
		return
	}
	g.once.Do(func() { g.released = true; g.claim.root.mu.Unlock(); g.claim.mu.Unlock() })
}

func (p *UncertainWrite) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	release := p.release
	p.mu.Unlock()
	release()
}
