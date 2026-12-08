package joblifecycle

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var ErrKindRegistrationBusy = errors.New("job kind still has lifecycle callbacks or unresolved work; retry close")

// KindRegistration is an opaque identity for an atomically installed owner,
// principal and optional deletion guard. TryClose is nonblocking and retryable.
type KindRegistration struct {
	mu              sync.Mutex
	transferred     atomic.Bool
	closingIntent   atomic.Bool
	done            chan struct{}
	doneOnce        sync.Once
	service         *Service
	kind            string
	storeUse        *jobfiles.StoreUseLease
	released        bool
	active          int
	pending         map[string]string
	activeIDs       map[string]bool
	closing, closed bool
}

func (s *Service) RegisterOwnedKind(kind string, owner Syncer, principal func(jobfiles.Job) (seam.OpaqueID, error), guard DeleteGuard) (*KindRegistration, error) {
	var slot *KindRegistration
	err := s.RegisterOwnedKindInto(kind, owner, principal, guard, &slot)
	return slot, err
}

// RegisterOwnedKindInto publishes the pre-reserved exact token into the
// caller-owned slot before installing its bundle. The caller must synchronize
// that slot with teardown and retain it through any postpublication panic.
func (s *Service) RegisterOwnedKindInto(kind string, owner Syncer, principal func(jobfiles.Job) (seam.OpaqueID, error), guard DeleteGuard, slot **KindRegistration) error {
	if slot == nil || *slot != nil {
		return fmt.Errorf("job kind registration slot is unavailable")
	}
	if s == nil || s.jobs == nil || kind == "" || owner == nil || principal == nil {
		return fmt.Errorf("job kind registration is incomplete")
	}
	if _, ok := owner.(lifecycleNotificationOwner); ok {
		return fmt.Errorf("owned kind requires an independently coordinated notification owner")
	}
	if _, ok := owner.(deferredDropSyncer); !ok {
		return fmt.Errorf("owned kind requires deferred drop")
	}
	if _, ok := owner.(deferredRestoreSyncer); !ok {
		return fmt.Errorf("owned kind requires deferred restore")
	}
	storeUse, err := s.jobs.TryRetainStoreUse(context.Background())
	if err != nil {
		return err
	}
	r := &KindRegistration{service: s, kind: kind, storeUse: storeUse, pending: make(map[string]string), activeIDs: make(map[string]bool), done: make(chan struct{})}
	if err := reserveKindDrain(r); err != nil {
		storeUse.Release()
		return err
	}
	*slot = r
	published := false
	defer func() {
		if !published {
			*slot = nil
			forgetKindDrain(r)
			storeUse.Release()
		}
	}()
	defer func() {
		if value := recover(); value != nil {
			if published {
				r.Transfer()
			}
			panic(value)
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.syncers[kind] != nil || s.archivePrincipals[kind] != nil || len(s.deleteGuards[kind]) != 0 || s.ownedKinds[kind] != nil {
		return fmt.Errorf("job kind %q already has registration state", kind)
	}
	if s.ownedKinds == nil {
		s.ownedKinds = make(map[string]*KindRegistration)
	}
	// The map entry is the rollback identity; no callbacks occur while
	// installing the bundle.
	s.ownedKinds[kind] = r
	defer func() {
		if !published && s.ownedKinds[kind] == r {
			delete(s.syncers, kind)
			delete(s.archivePrincipals, kind)
			delete(s.deleteGuards, kind)
			delete(s.ownedKinds, kind)
		}
	}()
	s.syncers[kind] = owner
	s.archivePrincipals[kind] = principal
	if guard != nil {
		s.deleteGuards[kind] = []DeleteGuard{guard}
	}
	s.archiveOwnerRevision++
	published = true
	return nil
}

// TryClose marks the exact bundle closing before checking its outstanding
// uses. A busy result leaves the original registration and scopes intact.
func (r *KindRegistration) TryClose() error {
	if r == nil || r.service == nil {
		return nil
	}
	select {
	case <-r.done:
		// Done closes only once the registration is closed, and closed is
		// final: no other caller holding r.mu can make it busy again.
		return nil
	default:
	}
	r.closingIntent.Store(true)
	if !r.mu.TryLock() {
		return ErrKindRegistrationBusy
	}
	// Done closes only after this registration's own lock is released, so a
	// caller woken by Done that asks again hears "closed", never "busy".
	closedNow := false
	defer func() {
		if closedNow {
			forgetKindDrain(r)
		}
	}()
	defer r.mu.Unlock()
	if r.closed {
		// Closed is final and written under r.mu; the service lock has
		// nothing to add, and another holder of it must not read as busy.
		return nil
	}
	s := r.service
	if !s.mu.TryLock() {
		return ErrKindRegistrationBusy
	}
	if s.ownedKinds[r.kind] != r {
		s.mu.Unlock()
		return fmt.Errorf("job kind registration identity changed")
	}
	if !r.closing {
		r.closing = true
		s.archiveOwnerRevision++
	}
	if r.active != 0 || len(r.pending) != 0 {
		s.mu.Unlock()
		return ErrKindRegistrationBusy
	}
	s.mu.Unlock()
	if !r.released {
		if err := r.storeUse.TryRelease(); err != nil {
			return ErrKindRegistrationBusy
		}
		r.released = true
	}
	if !s.mu.TryLock() {
		return ErrKindRegistrationBusy
	}
	delete(s.syncers, r.kind)
	delete(s.archivePrincipals, r.kind)
	delete(s.deleteGuards, r.kind)
	delete(s.ownedKinds, r.kind)
	r.closed = true
	s.archiveOwnerRevision++
	s.mu.Unlock()
	closedNow = true
	return nil
}

// Called only with service.mu; active use includes deferred notifications.
func (s *Service) enterOwnedKindLocked(kind, id, action string) (*KindRegistration, error) {
	r := s.ownedKinds[kind]
	if r == nil {
		return nil, nil
	}
	pending := r.pending[id]
	if r.activeIDs[id] || ((r.closing || r.closingIntent.Load()) && pending == "") {
		return nil, ErrKindRegistrationBusy
	}
	if pending != "" && pending != action {
		// An earlier action on this job stopped part-way. Whatever the operator asks next acts on the job as it
		// is now; the files and the owner are brought to that state, and success clears the note.
		s.logLater("job lifecycle: earlier unfinished action superseded by a new one", "module", "jobs", "job_id", id, "kind", kind, "unfinished", actionName(pending), "now", actionName(action))
	}
	r.active++
	r.activeIDs[id] = true
	return r, nil
}
func (r *KindRegistration) completeUse(id, action string, failed bool) {
	if r == nil {
		return
	}
	s := r.service
	s.mu.Lock()
	if failed {
		r.pending[id] = action // unfinished: closing the kind waits, and a repeat of any action finishes it
	}
	delete(r.activeIDs, id)
	r.active--
	s.mu.Unlock()
	signalKindDrain()
}
func (s *Service) holdSnapshotKindsLocked() func() {
	var held []*KindRegistration
	for _, r := range s.ownedKinds {
		if !r.closing && !r.closingIntent.Load() {
			r.active++
			held = append(held, r)
		}
	}
	return func() {
		s.mu.Lock()
		for _, r := range held {
			r.active--
		}
		s.mu.Unlock()
		signalKindDrain()
	}
}
