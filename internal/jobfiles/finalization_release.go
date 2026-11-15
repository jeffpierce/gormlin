package jobfiles

import (
	"errors"
	"sync"
	"sync/atomic"
)

var ErrFinalizationReleaseCapacity = errors.New("job finalization release capacity is busy; retry admission")

// Reservations are bounded and held before admission, never evicted after an
// uncertain effect. Each one keeps its wrapper/profile teardown busy.
const maxFinalizationReleaseSlots = 64

type FinalizationRelease struct {
	mu          sync.Mutex
	store       *Store
	pin         *FinalizationPin
	owner       *OwnerOperationLease
	transferred atomic.Bool
	handoff     bool
	ready       atomic.Bool
	closed      atomic.Bool
	wake        chan struct{}
	done        chan struct{}
	doneOnce    sync.Once
}

// BindOwner assigns release responsibility for a nonblocking owner lease to
// this pre-reserved slot. Busy leaves ownership with the caller.
func (r *FinalizationRelease) BindOwner(owner *OwnerOperationLease) error {
	if r == nil || owner == nil || !r.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer r.mu.Unlock()
	if r.closed.Load() || r.handoff || r.transferred.Load() || r.owner != nil || owner.store.rootAuthority != r.store.rootAuthority {
		return ErrFinalizationChanged
	}
	if !owner.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer owner.mu.Unlock()
	if owner.closed {
		return ErrFinalizationClosed
	}
	r.owner = owner
	return nil
}

// TryReserveFinalizationRelease must be called before the operation enters
// I/O. It never waits on the Store lifecycle mutex.
func (s *Store) TryReserveFinalizationRelease() (*FinalizationRelease, error) {
	return s.tryReserveFinalizationRelease(false)
}

// TryReserveFinalizationHandoff creates an intent-aware slot before a worker
// can race Manager shutdown. Transfer alone cannot drain it until the worker
// acknowledges transfer at bind or finishes all use with FinishHandoff.
func (s *Store) TryReserveFinalizationHandoff() (*FinalizationRelease, error) {
	return s.tryReserveFinalizationRelease(true)
}

func (s *Store) tryReserveFinalizationRelease(handoff bool) (*FinalizationRelease, error) {
	if s == nil || !s.lifeMu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer s.lifeMu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	if !s.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer s.mu.Unlock()
	if s.releaseReservations >= maxFinalizationReleaseSlots {
		return nil, ErrFinalizationReleaseCapacity
	}
	root := s.rootAuthority
	if !root.releaseDrainMu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer root.releaseDrainMu.Unlock()
	owner := root.releaseDrain
	start := false
	if owner == nil {
		owner = &releaseDrainOwner{root: root, wake: make(chan struct{}, 1), slots: make(map[*FinalizationRelease]struct{})}
		root.releaseDrain = owner
		start = true
	}
	if s.releaseSlots == nil {
		s.releaseSlots = make(map[*FinalizationRelease]struct{})
	}
	slot := &FinalizationRelease{store: s, handoff: handoff, wake: owner.wake, done: make(chan struct{})}
	s.releaseSlots[slot] = struct{}{}
	owner.slots[slot] = struct{}{}
	s.releaseReservations++
	s.uses++
	if start {
		go owner.run()
	}
	return slot, nil
}

// Bind assigns release responsibility for the exact original pin before I/O.
// The operation may still use that pin until Transfer. Busy leaves its release
// ownership with the caller. It does not wait on the pin mutex.
func (r *FinalizationRelease) Bind(pin *FinalizationPin) error {
	if r == nil || pin == nil || !r.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer r.mu.Unlock()
	if r.closed.Load() || r.handoff || r.transferred.Load() || r.pin != nil || pin.root != r.store.rootAuthority {
		return ErrFinalizationChanged
	}
	if !pin.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer pin.mu.Unlock()
	if pin.closed {
		return ErrFinalizationClosed
	}
	r.pin = pin
	return nil
}

// BindOrTransfer atomically binds a pin or observes earlier shutdown intent.
// If transferred is true, the pin is owned by Jobs and the worker must not
// use it or create further resources. Busy leaves pin ownership unchanged.
func (r *FinalizationRelease) BindOrTransfer(pin *FinalizationPin) (transferred bool, err error) {
	if r == nil || pin == nil || !r.mu.TryLock() {
		return false, ErrFinalizationBusy
	}
	defer r.mu.Unlock()
	if r.closed.Load() || !r.handoff || r.ready.Load() || r.pin != nil || pin.root != r.store.rootAuthority {
		return false, ErrFinalizationChanged
	}
	if !pin.mu.TryLock() {
		return false, ErrFinalizationBusy
	}
	defer pin.mu.Unlock()
	if pin.closed {
		return false, ErrFinalizationClosed
	}
	r.pin = pin
	if r.transferred.Load() {
		r.ready.Store(true)
		r.signalDrain()
		return true, nil
	}
	return false, nil
}

// BindOwnerOrTransfer has the same ownership rule for an owner lease. A true
// result ends the worker's admission; it must not create or use more resources.
func (r *FinalizationRelease) BindOwnerOrTransfer(owner *OwnerOperationLease) (transferred bool, err error) {
	if r == nil || owner == nil || !r.mu.TryLock() {
		return false, ErrFinalizationBusy
	}
	defer r.mu.Unlock()
	if r.closed.Load() || !r.handoff || r.ready.Load() || r.owner != nil || owner.store.rootAuthority != r.store.rootAuthority {
		return false, ErrFinalizationChanged
	}
	if !owner.mu.TryLock() {
		return false, ErrFinalizationBusy
	}
	defer owner.mu.Unlock()
	if owner.closed {
		return false, ErrFinalizationClosed
	}
	r.owner = owner
	if r.transferred.Load() {
		r.ready.Store(true)
		r.signalDrain()
		return true, nil
	}
	return false, nil
}

// FinishHandoff acknowledges that the worker has stopped using every bound
// resource. An unstarted worker may be finished only after its caller proves
// it cannot start; cancellation of an entered I/O is not that proof.
func (r *FinalizationRelease) FinishHandoff() error {
	if r == nil || !r.handoff {
		return ErrFinalizationChanged
	}
	if r.closed.Load() {
		return nil
	}
	r.ready.Store(true)
	r.signalDrain()
	return nil
}

// Transfer hands a still-owned reservation to Jobs for later drain. The
// caller must stop using the bound pin after a successful transfer.
func (r *FinalizationRelease) Transfer() error {
	if r == nil {
		return ErrFinalizationChanged
	}
	if r.closed.Load() {
		return nil
	}
	r.transferred.Store(true)
	r.signalDrain()
	return nil
}

// TryRelease never waits. Busy retains the slot and any original pin; even
// if the pin closed before lifecycle contention, wrapper teardown stays busy.
func (r *FinalizationRelease) TryRelease() error {
	if r == nil || !r.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer func() {
		completed := r.closed.Load()
		r.mu.Unlock()
		if completed {
			r.signalCompletion()
		}
	}()
	return r.tryReleaseLocked()
}

func (r *FinalizationRelease) tryReleaseLocked() error {
	if r.closed.Load() {
		return nil
	}
	if r.handoff && !r.ready.Load() {
		return ErrFinalizationBusy
	}
	if r.pin != nil {
		if err := r.pin.TryClose(); err != nil {
			return err
		}
	}
	if r.owner != nil {
		if err := r.owner.TryRelease(); err != nil {
			return err
		}
	}
	s := r.store
	if !s.lifeMu.TryLock() {
		return ErrFinalizationBusy
	}
	if !s.mu.TryLock() {
		s.lifeMu.Unlock()
		return ErrFinalizationBusy
	}
	root := s.rootAuthority
	if !root.releaseDrainMu.TryLock() {
		s.mu.Unlock()
		s.lifeMu.Unlock()
		return ErrFinalizationBusy
	}
	delete(s.releaseSlots, r)
	last := false
	if root.releaseDrain != nil {
		delete(root.releaseDrain.slots, r)
		last = len(root.releaseDrain.slots) == 0
	}
	s.uses--
	s.releaseReservations--
	r.closed.Store(true)
	root.releaseDrainMu.Unlock()
	s.mu.Unlock()
	s.lifeMu.Unlock()
	if last {
		r.signalDrain()
	}
	return nil
}
