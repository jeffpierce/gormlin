package jobfiles

import (
	"context"
	"errors"
	"sync"
)

var (
	ErrFinalizationBusy    = errors.New("job finalization is busy; retry the same retained attempt")
	ErrFinalizationChanged = errors.New("job changed while its retained attempt was verified")
	ErrFinalizationClosed  = errors.New("job finalization observation is closed")
)

// finalizationWatch is kept only while observations of this ID exist. All
// fields are protected by the root-shared Jobs placement mutex.
type finalizationWatch struct {
	revision  uint64
	refs      int
	exhausted bool
}

// FinalizationPin observes mutations to one job while its owner verifies an
// exact retained attempt. It is not an owner lease or evidence of a write.
type FinalizationPin struct {
	root           *rootAuthority
	id             string
	watch          *finalizationWatch
	revision       uint64
	finish         func()
	mu             sync.Mutex
	closed         bool
	released       bool
	guarded        bool
	attempted      bool
	closeRequested bool
}

// BeginFinalization must run before the caller opens or syncs the retained
// attempt. The caller must Close the pin after releasing its own locks.
func (s *Store) BeginFinalization(id string) (*FinalizationPin, error) {
	if _, err := path(id); err != nil {
		return nil, err
	}
	finish, err := s.beginUse()
	if err != nil {
		return nil, err
	}
	defer finish()
	release, err := s.RetainAuthority()
	if err != nil {
		return nil, err
	}
	root := s.rootAuthority
	root.mu.Lock()
	if err := s.refuseUncertainLocked(id); err != nil {
		root.mu.Unlock()
		release()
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
		root.mu.Unlock()
		release()
		return nil, ErrFinalizationChanged
	}
	watch.refs++
	result := &FinalizationPin{root: root, id: id, watch: watch, revision: watch.revision, finish: release}
	root.mu.Unlock()
	return result, nil
}

// noteFinalizationMutationLocked runs with the shared placement mutex held,
// immediately before any operation can mutate this ID's retained envelope or
// placement, including an attempt that later fails or panics.
func (s *Store) noteFinalizationMutationLocked(id string) {
	watch := s.finalization[id]
	if watch == nil || watch.exhausted {
		return
	}
	if watch.revision == ^uint64(0) {
		watch.exhausted = true
		return
	}
	watch.revision++
}

// lockAttempt joins an original write to its existing observation. It takes
// the pin mutex before the shared Jobs mutex, and never waits while a kind
// owner may hold its projection lock. The successful caller must defer
// unlockAttempt; no external callbacks are allowed under these locks.
func (p *FinalizationPin) lockAttempt(ctx context.Context, s *Store, id string) error {
	if p == nil || s == nil || ctx == nil {
		return ErrFinalizationClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	done := ctx.Done()
	if !p.mu.TryLock() {
		return ErrFinalizationBusy
	}
	if p.closed {
		p.mu.Unlock()
		return ErrFinalizationClosed
	}
	if p.guarded {
		p.mu.Unlock()
		return ErrFinalizationBusy
	}
	if p.attempted || p.id != id || p.root != s.rootAuthority {
		p.mu.Unlock()
		return ErrFinalizationChanged
	}
	if !s.mu.TryLock() {
		p.mu.Unlock()
		return ErrFinalizationBusy
	}
	if err := s.checkEnvelopeAdmissionLocked(id); err != nil {
		s.mu.Unlock()
		p.mu.Unlock()
		return err
	}
	if s.activeSidecars[id] != 0 {
		s.mu.Unlock()
		p.mu.Unlock()
		return ErrFinalizationBusy
	}
	select {
	case <-done:
		s.mu.Unlock()
		p.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		return context.Canceled
	default:
	}
	if s.finalization[id] != p.watch || p.watch.exhausted || p.watch.revision != p.revision {
		s.mu.Unlock()
		p.mu.Unlock()
		return ErrFinalizationChanged
	}
	return nil
}

// advanceAttemptLocked invalidates peer observations while rebasing this pin
// onto its own exact attempt, before the writer can have an effect. It must be
// called once between a successful lockAttempt and that writer invocation.
func (p *FinalizationPin) advanceAttemptLocked(s *Store) error {
	if p.watch.exhausted || p.watch.revision == ^uint64(0) {
		p.watch.exhausted = true
		return ErrFinalizationChanged
	}
	s.noteFinalizationMutationLocked(p.id)
	p.revision = p.watch.revision
	p.attempted = true
	return nil
}

func (p *FinalizationPin) unlockAttempt(s *Store) {
	s.mu.Unlock()
	p.mu.Unlock()
}

// TryCommit attempts a short finalization guard without waiting. The caller
// acquires its own projection locks first, then calls TryCommit after the
// exact attempted envelope has been independently synced and verified. While
// the returned guard is held the caller may only update its in-memory owner
// projection: no storage calls, I/O, callbacks, notifications, or logging.
// Release the guard before owner locks and all notifications. Busy, changed,
// and cancellation never consume or resolve the caller's retained attempt.
func (p *FinalizationPin) TryCommit(ctx context.Context) (func(), error) {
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
	if p.guarded {
		p.mu.Unlock()
		return nil, ErrFinalizationBusy
	}
	root := p.root
	if !root.mu.TryLock() {
		p.mu.Unlock()
		return nil, ErrFinalizationBusy
	}
	if err := ctx.Err(); err != nil {
		root.mu.Unlock()
		p.mu.Unlock()
		return nil, err
	}
	if root.finalization[p.id] != p.watch || p.watch.exhausted || p.watch.revision != p.revision {
		root.mu.Unlock()
		p.mu.Unlock()
		return nil, ErrFinalizationChanged
	}
	if root.activeSidecars[p.id] != 0 {
		root.mu.Unlock()
		p.mu.Unlock()
		return nil, ErrFinalizationBusy
	}
	if root.uncertainWrites[p.id] != nil {
		root.mu.Unlock()
		p.mu.Unlock()
		return nil, ErrWriteUnconfirmed
	}
	p.guarded = true
	p.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			root.mu.Unlock()
			p.mu.Lock()
			p.guarded = false
			closeNow := p.closed
			p.mu.Unlock()
			if closeNow {
				p.dropWatch()
			}
		})
	}, nil
}
