package jobfiles

import (
	"fmt"
	"sync"
)

// PlacementLease excludes registered work for one job through placement and
// the lifecycle owner's projection update. It holds no mutex during I/O.
type PlacementLease struct {
	store     *Store
	id        string
	state     *ownerOperationState
	once      sync.Once
	finishUse func()
}

// SetUnsettled records that file placement needs its owning projection to be
// reconciled. Owner work is held until a retry has reconciled it.
func (p *PlacementLease) SetUnsettled(unsettled bool) {
	p.store.ownerMu.Lock()
	release := false
	if unsettled {
		if p.store.placementUnsettled == nil {
			p.store.placementUnsettled = make(map[string]bool)
		}
		if !p.store.placementUnsettled[p.id] {
			// The active placement lease keeps this authority registered.
			if !retainRoot(p.store.rootAuthority) {
				p.store.ownerMu.Unlock()
				panic("jobfiles: placement authority was released")
			}
			p.store.placementUnsettled[p.id] = true
		}
	} else {
		release = p.store.placementUnsettled[p.id]
		delete(p.store.placementUnsettled, p.id)
	}
	p.store.ownerMu.Unlock()
	if release {
		releaseRoot(p.store.rootAuthority)
	}
}

// BeginPlacement refuses an active owner instead of delaying an operator
// request. New owners wait cancellably until the caller releases the lease.
func (s *Store) BeginPlacement(id string) (*PlacementLease, error) {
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
	if state.active != 0 || state.placement != nil {
		state.mu.Unlock()
		s.releaseOwnerState(id, state)
		return nil, fmt.Errorf("job %s has owner work or a placement in progress; retry after it settles", id)
	}
	state.placement = make(chan struct{})
	state.revision++
	state.mu.Unlock()
	admitted = true
	return &PlacementLease{store: s, id: id, state: state, finishUse: finishUse}, nil
}

// Release wakes all waiting owners after the projection has been reconciled.
func (p *PlacementLease) Release() {
	if p == nil {
		return
	}
	p.once.Do(func() {
		p.state.mu.Lock()
		wait := p.state.placement
		p.state.placement = nil
		p.state.revision++
		close(wait)
		p.state.mu.Unlock()
		p.store.releaseOwnerState(p.id, p.state)
		p.finishUse()
	})
}

// Move returns its notification separately so the caller can release both
// placement and lifecycle ownership before invoking the sink.
func (p *PlacementLease) Move(archive bool) (func(), error) {
	to := Folder
	if archive {
		to = ArchiveFolder
	}
	return p.store.placeDeferred(p.id, to)
}
