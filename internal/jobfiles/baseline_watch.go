package jobfiles

import (
	"context"
	"errors"
	"sync"
)

// MaxBaselineWatchEntries is the per-root aggregate memory budget. Exceeding
// it fails the complete baseline; no IDs are silently omitted.
const MaxBaselineWatchEntries = 10000

// MaxBaselineWatchBatches bounds even empty or concurrently replaced scans.
const MaxBaselineWatchBatches = 64

var ErrBaselineWatchCapacity = errors.New("jobs baseline watch capacity exhausted; release a prior baseline and retry")

type baselineEntry struct {
	watch    *finalizationWatch
	revision uint64
}

// BaselineWatch retains per-ID observations of one complete retained scan.
// It owns one root reference, not a setup handoff reservation per ID.
type BaselineWatch struct {
	mu                sync.Mutex
	root              *rootAuthority
	stamp             RetainedStamp
	entries           map[string]baselineEntry
	release           func()
	selectedLease     *OwnerOperationLease
	closed, published bool
}

// BeginBaselineWatch checks the original strict scan stamp while installing
// every ID. The caller must subsequently publish through TryPublish.
func (s *Store) BeginBaselineWatch(stamp RetainedStamp, ids []string) (*BaselineWatch, error) {
	if stamp.Epoch == "" {
		return nil, ErrRetainedChanged
	}
	if len(ids) > MaxBaselineWatchEntries {
		return nil, ErrBaselineWatchCapacity
	}
	unique := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if _, err := path(id); err != nil {
			return nil, err
		}
		if _, ok := unique[id]; ok {
			return nil, ErrRetainedChanged
		}
		unique[id] = struct{}{}
	}
	release, err := s.RetainAuthority()
	if err != nil {
		return nil, err
	}
	root := s.rootAuthority
	root.mu.Lock()
	if root.retainedEpoch != stamp.Epoch || root.retainedRevision != stamp.Revision {
		root.mu.Unlock()
		release()
		return nil, ErrRetainedChanged
	}
	if len(root.uncertainWrites) != 0 {
		root.mu.Unlock()
		release()
		return nil, ErrWriteUnconfirmed
	}
	if root.baselineBatchCount >= MaxBaselineWatchBatches || root.baselineWatchCount+len(ids) > MaxBaselineWatchEntries {
		root.mu.Unlock()
		release()
		return nil, ErrBaselineWatchCapacity
	}
	for _, id := range ids {
		if w := root.finalization[id]; w != nil && w.exhausted {
			root.mu.Unlock()
			release()
			return nil, ErrFinalizationChanged
		}
	}
	if root.finalization == nil {
		root.finalization = make(map[string]*finalizationWatch)
	}
	b := &BaselineWatch{root: root, stamp: stamp, entries: make(map[string]baselineEntry, len(ids)), release: release}
	for _, id := range ids {
		w := root.finalization[id]
		if w == nil {
			w = &finalizationWatch{}
			root.finalization[id] = w
		}
		w.refs++
		b.entries[id] = baselineEntry{w, w.revision}
	}
	root.baselineWatchCount += len(ids)
	root.baselineBatchCount++
	root.mu.Unlock()
	return b, nil
}

// BaselinePublishGuard protects pure in-memory publication; call Commit only
// after the complete staged projection has been installed, then Release.
type BaselinePublishGuard struct {
	batch     *BaselineWatch
	states    []*ownerOperationState
	committed bool
	released  bool
	once      sync.Once
}

func (b *BaselineWatch) TryPublish(ctx context.Context) (*BaselinePublishGuard, error) {
	if b == nil || ctx == nil {
		return nil, ErrFinalizationClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	done := ctx.Done()
	if !b.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	if b.closed || b.published {
		b.mu.Unlock()
		return nil, ErrFinalizationClosed
	}
	lease := b.selectedLease
	if lease != nil {
		if !lease.mu.TryLock() {
			b.mu.Unlock()
			return nil, ErrFinalizationBusy
		}
		if lease.closed {
			lease.mu.Unlock()
			b.mu.Unlock()
			return nil, ErrFinalizationChanged
		}
	}
	r := b.root
	if !r.ownerMu.TryLock() {
		if lease != nil {
			lease.mu.Unlock()
		}
		b.mu.Unlock()
		return nil, ErrFinalizationBusy
	}
	states := make([]*ownerOperationState, 0, len(b.entries))
	unlock := func() {
		for _, s := range states {
			s.mu.Unlock()
		}
		r.ownerMu.Unlock()
		if lease != nil {
			lease.mu.Unlock()
		}
		b.mu.Unlock()
	}
	for id := range b.entries {
		if r.placementUnsettled[id] {
			unlock()
			return nil, ErrFinalizationBusy
		}
		if st := r.ownerOperations[id]; st != nil {
			if !st.mu.TryLock() {
				unlock()
				return nil, ErrFinalizationBusy
			}
			states = append(states, st)
			if st.placement != nil {
				unlock()
				return nil, ErrFinalizationBusy
			}
		}
	}
	if !r.mu.TryLock() {
		unlock()
		return nil, ErrFinalizationBusy
	}
	fail := func(err error) (*BaselinePublishGuard, error) { r.mu.Unlock(); unlock(); return nil, err }
	// Do not invoke caller-supplied context methods under owner or root locks.
	// A closed Done channel is rechecked for its cause after releasing them.
	select {
	case <-done:
		r.mu.Unlock()
		unlock()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, context.Canceled
	default:
	}
	if lease == nil {
		if len(r.uncertainWrites) != 0 {
			return fail(ErrWriteUnconfirmed)
		}
		if r.retainedEpoch != b.stamp.Epoch || r.retainedRevision != b.stamp.Revision {
			return fail(ErrRetainedChanged)
		}
	}
	for id, e := range b.entries {
		if r.uncertainWrites[id] != nil {
			return fail(ErrWriteUnconfirmed)
		}
		if r.activeSidecars[id] != 0 {
			return fail(ErrFinalizationBusy)
		}
		if r.finalization[id] != e.watch || e.watch.exhausted || e.watch.revision != e.revision {
			return fail(ErrFinalizationChanged)
		}
	}
	return &BaselinePublishGuard{batch: b, states: states}, nil
}
func (g *BaselinePublishGuard) Commit() error {
	if g == nil || g.released || g.committed {
		return ErrFinalizationClosed
	}
	g.batch.published = true
	g.committed = true
	return nil
}
func (g *BaselinePublishGuard) Release() {
	if g == nil {
		return
	}
	g.once.Do(func() {
		g.released = true
		r := g.batch.root
		r.mu.Unlock()
		for _, s := range g.states {
			s.mu.Unlock()
		}
		r.ownerMu.Unlock()
		if g.batch.selectedLease != nil {
			g.batch.selectedLease.mu.Unlock()
		}
		g.batch.mu.Unlock()
	})
}

// Close may wait and must run after all owner locks and publication guards.
// Outstanding promoted pins and unresolved attempts have independent holds.
func (b *BaselineWatch) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	r := b.root
	r.mu.Lock()
	if b.selectedLease != nil {
		r.baselineSelectedCount--
	} else {
		for id, e := range b.entries {
			if r.finalization[id] == e.watch {
				e.watch.refs--
				if e.watch.refs == 0 {
					delete(r.finalization, id)
				}
			}
		}
		r.baselineWatchCount -= len(b.entries)
		r.baselineBatchCount--
	}
	r.mu.Unlock()
	b.mu.Unlock()
	b.release()
}
