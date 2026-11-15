package jobfiles

import (
	"context"
	"sync"
)

// RetainedSnapshotPin keeps the exact root generation alive between a strict
// inventory scan and publication of its derived in-memory projection.
type RetainedSnapshotPin struct {
	mu      sync.Mutex
	root    *rootAuthority
	stamp   RetainedStamp
	release func()
	closed  bool
}

// BeginRetainedSnapshot must run outside projection locks. A stamp from a
// different authority, or one invalidated since scanning, fails TryCommit.
func (s *Store) BeginRetainedSnapshot(stamp RetainedStamp) (*RetainedSnapshotPin, error) {
	if stamp.Epoch == "" {
		return nil, ErrRetainedChanged
	}
	release, err := s.RetainAuthority()
	if err != nil {
		return nil, err
	}
	return &RetainedSnapshotPin{root: s.rootAuthority, stamp: stamp, release: release}, nil
}

// TryCommit never waits. While the guard is held callers may only publish
// in-memory state: no storage, I/O, callbacks, notifications or logging.
// The guard must be released before owner locks; Close runs after owner locks.
func (p *RetainedSnapshotPin) TryCommit(ctx context.Context) (func(), error) {
	if p == nil || ctx == nil {
		return nil, ErrFinalizationClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !p.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	if p.closed {
		p.mu.Unlock()
		return nil, ErrFinalizationClosed
	}
	if !p.root.mu.TryLock() {
		p.mu.Unlock()
		return nil, ErrFinalizationBusy
	}
	if err := ctx.Err(); err != nil {
		p.root.mu.Unlock()
		p.mu.Unlock()
		return nil, err
	}
	if len(p.root.uncertainWrites) != 0 {
		p.root.mu.Unlock()
		p.mu.Unlock()
		return nil, ErrWriteUnconfirmed
	}
	if p.stamp.Epoch != p.root.retainedEpoch || p.stamp.Revision != p.root.retainedRevision {
		p.root.mu.Unlock()
		p.mu.Unlock()
		return nil, ErrRetainedChanged
	}
	var once sync.Once
	return func() { once.Do(func() { p.root.mu.Unlock(); p.mu.Unlock() }) }, nil
}

// Close may wait and must be called after the guard and owner locks release.
func (p *RetainedSnapshotPin) Close() {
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
