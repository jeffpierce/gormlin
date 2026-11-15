package jobfiles

import (
	"context"
	"sync"
)

// TryRetainedStamp never waits for a Jobs or wrapper mutex. It does no disk
// I/O; an error is not an empty or complete inventory.
func (s *Store) TryRetainedStamp(ctx context.Context) (RetainedStamp, error) {
	if s == nil || ctx == nil {
		return RetainedStamp{}, ErrStoreClosed
	}
	if err := ctx.Err(); err != nil {
		return RetainedStamp{}, err
	}
	if !s.lifeMu.TryLock() {
		return RetainedStamp{}, ErrFinalizationBusy
	}
	defer s.lifeMu.Unlock()
	if s.closed {
		return RetainedStamp{}, ErrStoreClosed
	}
	if !s.mu.TryLock() {
		return RetainedStamp{}, ErrFinalizationBusy
	}
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return RetainedStamp{}, err
	}
	if len(s.uncertainWrites) != 0 {
		return RetainedStamp{}, ErrWriteUnconfirmed
	}
	if s.retainedEpoch == "" {
		s.retainedEpoch = s.generation
	}
	return RetainedStamp{Epoch: s.retainedEpoch, Revision: s.retainedRevision}, nil
}

// TryBeginFinalization retains the original revision and root without waiting
// on lifecycle, root-registry or Jobs mutexes; it does no filesystem I/O.
func (s *Store) TryBeginFinalization(ctx context.Context, id string) (*FinalizationPin, error) {
	if s == nil || ctx == nil {
		return nil, ErrStoreClosed
	}
	if _, err := path(id); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !s.lifeMu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer s.lifeMu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	if !rootAuthorities.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer rootAuthorities.Unlock()
	root := s.rootAuthority
	if root == nil || rootAuthorities.byKey[root.key] != root || root.refs < 1 {
		return nil, ErrStoreClosed
	}
	if !root.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer root.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.refuseUncertainLocked(id); err != nil {
		return nil, err
	}
	if root.finalization == nil {
		root.finalization = make(map[string]*finalizationWatch)
	}
	watch := root.finalization[id]
	if watch == nil {
		watch = &finalizationWatch{}
		root.finalization[id] = watch
	}
	if watch.exhausted {
		return nil, ErrFinalizationChanged
	}
	watch.refs++
	root.refs++
	var once sync.Once
	release := func() { once.Do(func() { releaseRoot(root) }) }
	return &FinalizationPin{root: root, id: id, watch: watch, revision: watch.revision, finish: release}, nil
}

// OwnerOperationLease retains same-job placement ownership until TryRelease
// succeeds. A busy release must be retried; it never discards the lease.
type OwnerOperationLease struct {
	mu     sync.Mutex
	store  *Store
	id     string
	state  *ownerOperationState
	closed bool
}

// TryBeginOwnerOperation admits no effect on busy/cancel. The caller must
// re-read and revalidate exact durable identity after admission.
func (s *Store) TryBeginOwnerOperation(ctx context.Context, id string) (*OwnerOperationLease, error) {
	if s == nil || ctx == nil {
		return nil, ErrStoreClosed
	}
	if _, err := path(id); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !s.lifeMu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer s.lifeMu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	if !s.ownerMu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer s.ownerMu.Unlock()
	state := s.ownerOperations[id]
	if state == nil {
		state = &ownerOperationState{}
	}
	if !state.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer state.mu.Unlock()
	if state.placement != nil || s.placementUnsettled[id] {
		return nil, ErrFinalizationBusy
	}
	if !s.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.refuseUncertainLocked(id); err != nil {
		return nil, err
	}
	if _, retired := s.retired[id]; retired {
		return nil, ErrFinalizationChanged
	}
	if s.ownerOperations == nil {
		s.ownerOperations = make(map[string]*ownerOperationState)
	}
	s.ownerOperations[id] = state
	state.refs++
	state.active++
	state.revision++
	s.uses++
	return &OwnerOperationLease{store: s, id: id, state: state}, nil
}

// TryRelease uses only try-locks and keeps the exact lease alive on busy.
func (p *OwnerOperationLease) TryRelease() error {
	if p == nil || !p.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	s, state := p.store, p.state
	if !state.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer state.mu.Unlock()
	if !s.ownerMu.TryLock() {
		return ErrFinalizationBusy
	}
	defer s.ownerMu.Unlock()
	if !s.lifeMu.TryLock() {
		return ErrFinalizationBusy
	}
	defer s.lifeMu.Unlock()
	state.active--
	state.revision++
	state.refs--
	if state.refs == 0 {
		delete(s.ownerOperations, p.id)
	}
	s.uses--
	p.closed = true
	return nil
}
