package jobfiles

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// ownerOperationState exists only while an owner operation or verifier refers
// to it. A verifier retains its state through callbacks, so even a completed
// operation changes its revision and invalidates that verifier's snapshot.
type ownerOperationState struct {
	mu        sync.Mutex
	revision  uint64
	active    int
	placement chan struct{}
	refs      int // protected by Store.ownerMu
}

// BeginOwnerOperation registers work that may establish or settle an
// obligation for job id. The returned function must run after all effects,
// including asynchronous callbacks, have finished. No lock is held while the
// owner works. Callers must re-read and validate the exact retained job after
// registering; registration itself is not evidence that a job exists.
func (s *Store) BeginOwnerOperation(ctx context.Context, id string) (func(), error) {
	finishUse, err := s.beginUse()
	if err != nil {
		return nil, err
	}
	admitted := false
	defer func() {
		if !admitted {
			finishUse()
		}
	}()
	if _, err := path(id); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	state := s.retainOwnerState(id)
	state.mu.Lock()
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for state.placement != nil {
		wait := state.placement
		state.mu.Unlock()
		if timer == nil {
			timer = time.NewTimer(time.Second)
		}
		select {
		case <-ctx.Done():
			s.releaseOwnerState(id, state)
			return nil, ctx.Err()
		case <-timer.C:
			s.releaseOwnerState(id, state)
			return nil, fmt.Errorf("job %s placement is still being reconciled; retry owner work", id)
		case <-wait:
		}
		state.mu.Lock()
	}
	s.ownerMu.Lock()
	unsettled := s.placementUnsettled[id]
	s.ownerMu.Unlock()
	if unsettled {
		state.mu.Unlock()
		s.releaseOwnerState(id, state)
		return nil, fmt.Errorf("job %s placement needs owner reconciliation; retry the placement first", id)
	}
	if err := ctx.Err(); err != nil {
		state.mu.Unlock()
		s.releaseOwnerState(id, state)
		return nil, err
	}
	s.mu.Lock()
	_, retired := s.retired[id]
	s.mu.Unlock()
	if retired {
		state.mu.Unlock()
		s.releaseOwnerState(id, state)
		return nil, fmt.Errorf("job %s was deleted; its owner work cannot be admitted", id)
	}
	state.active++
	state.revision++
	state.mu.Unlock()
	var once sync.Once
	admitted = true
	return func() {
		once.Do(func() {
			state.mu.Lock()
			state.active--
			state.revision++
			state.mu.Unlock()
			s.releaseOwnerState(id, state)
			finishUse()
		})
	}, nil
}

// DeleteVerification pins a revision across owner verification callbacks.
// It is valid only for this store and one commit or cancellation.
type DeleteVerification struct {
	store     *Store
	id        string
	state     *ownerOperationState
	revision  uint64
	consumed  bool
	finishUse func()
}

func (s *Store) BeginDeleteVerification(id string) (*DeleteVerification, error) {
	finishUse, err := s.beginUse()
	if err != nil {
		return nil, err
	}
	admitted := false
	defer func() {
		if !admitted {
			finishUse()
		}
	}()
	if _, err := path(id); err != nil {
		return nil, err
	}
	state := s.retainOwnerState(id)
	state.mu.Lock()
	defer state.mu.Unlock()
	s.ownerMu.Lock()
	unsettled := s.placementUnsettled[id]
	s.ownerMu.Unlock()
	if state.active != 0 || state.placement != nil || unsettled {
		s.releaseOwnerState(id, state)
		return nil, fmt.Errorf("job %s has owner work in progress; retry deletion after it settles", id)
	}
	admitted = true
	return &DeleteVerification{store: s, id: id, state: state, revision: state.revision, finishUse: finishUse}, nil
}

// Commit locks only the short revision/placement join. The returned
// notification must be called after all outer locks are released, even when
// err reports a partially completed sidecar removal.
func (v *DeleteVerification) Commit(expected Job, by string) (notify func(), err error) {
	s := v.store
	v.state.mu.Lock()
	if v.consumed {
		v.state.mu.Unlock()
		return nil, fmt.Errorf("job %s deletion verification was already completed", v.id)
	}
	v.consumed = true
	defer func() {
		v.state.mu.Unlock()
		s.releaseOwnerState(v.id, v.state)
		v.finishUse()
	}()
	if expected.ID != v.id || v.state.active != 0 || v.state.placement != nil || v.state.revision != v.revision {
		return nil, fmt.Errorf("job %s owner work changed while deletion was verified; retry deletion", v.id)
	}
	return s.deleteRetainedDeferred(v.id, by, &expected)
}

// Cancel releases an unused verification snapshot.
func (v *DeleteVerification) Cancel() {
	s := v.store
	v.state.mu.Lock()
	if !v.consumed {
		v.consumed = true
		v.state.mu.Unlock()
		s.releaseOwnerState(v.id, v.state)
		v.finishUse()
		return
	}
	v.state.mu.Unlock()
}

func (s *Store) retainOwnerState(id string) *ownerOperationState {
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	if s.ownerOperations == nil {
		s.ownerOperations = make(map[string]*ownerOperationState)
	}
	state := s.ownerOperations[id]
	if state == nil {
		state = &ownerOperationState{}
		s.ownerOperations[id] = state
	}
	state.refs++
	return state
}

func (s *Store) releaseOwnerState(id string, state *ownerOperationState) {
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	state.refs--
	if state.refs == 0 {
		delete(s.ownerOperations, id)
	}
}
