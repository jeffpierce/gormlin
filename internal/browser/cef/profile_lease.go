//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"
import (
	"context"
	"errors"
	"sync"
)

type profileState struct {
	ready       int
	destroyed   bool
	transferred bool
	retire      *ProfileRetireTicket
}
type profileLeaseGroup struct {
	mu             sync.Mutex
	host           *Host
	generation     SecureGeneration
	refs           uint64
	nativeReleased bool
}
type ProfileLease struct {
	group    *profileLeaseGroup
	mu       sync.Mutex
	released bool
}

func (p *ProfileLease) Generation() SecureGeneration {
	if p == nil || p.group == nil {
		return SecureGeneration{}
	}
	return p.group.generation
}
func (p *ProfileLease) nativeIdentity() (uint64, uint64) {
	g := p.Generation()
	return g.epoch, g.token
}
func retainCookieProfile(p *ProfileLease) (*ProfileLease, error) {
	if p == nil || p.group == nil {
		return nil, errors.New("cef: missing profile lease")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.released {
		return nil, errors.New("cef: released profile lease")
	}
	p.group.mu.Lock()
	defer p.group.mu.Unlock()
	if p.group.nativeReleased || p.group.refs == 0 {
		return nil, errors.New("cef: retired profile claim")
	}
	p.group.refs++
	return &ProfileLease{group: p.group}, nil
}
func (p *ProfileLease) Release() {
	if p == nil || p.group == nil {
		return
	}
	p.mu.Lock()
	if p.released {
		p.mu.Unlock()
		return
	}
	p.released = true
	p.mu.Unlock()
	g := p.group
	g.mu.Lock()
	g.refs--
	last := g.refs == 0
	g.mu.Unlock()
	if !last {
		return
	}
	h := g.host
	h.life.mu.Lock()
	h.life.profileReleases[g] = true
	h.life.mu.Unlock()
	h.Dispatch(context.Background(), DispatchLifecycle, nil, func() error { h.flushProfileReleases(); return nil })
	h.wakeLifecycle()
}

// Called only on the native owner thread. A refused post keeps this obligation
// in the Host; its next lifecycle step executes it once, never by timeout.
func (h *Host) flushProfileReleases() {
	h.life.mu.Lock()
	groups := make([]*profileLeaseGroup, 0, len(h.life.profileReleases))
	for g := range h.life.profileReleases {
		groups = append(groups, g)
	}
	h.life.mu.Unlock()
	for _, g := range groups {
		g.mu.Lock()
		release := !g.nativeReleased && g.refs == 0
		if release {
			g.nativeReleased = true
		}
		done := g.nativeReleased
		g.mu.Unlock()
		// The UI-thread claim is unique; no Go lock crosses a reentrant native
		// final-release callback. Zero Go refs already fences further retains.
		if release {
			C.shim_profile_release(C.uint64_t(g.generation.epoch), C.uint64_t(g.generation.token))
		}
		if done {
			h.life.mu.Lock()
			delete(h.life.profileReleases, g)
			h.life.mu.Unlock()
		}
	}
}
func (h *Host) profileState(g SecureGeneration) *profileState {
	p := h.life.profiles[g]
	if p == nil {
		p = &profileState{}
		h.life.profiles[g] = p
	}
	return p
}

//export goCefProfileChanged
func goCefProfileChanged(epoch, generation C.ulonglong, state C.int) {
	owner, ok := nativeHosts.Load(uint64(epoch))
	if !ok {
		return
	}
	h := owner.(*Host)
	g := SecureGeneration{uint64(epoch), uint64(generation)}
	h.life.mu.Lock()
	p := h.profileState(g)
	switch state {
	case 1:
		p.ready = 1
	case -1:
		p.ready = -1
	case 2:
		p.transferred = true
	case 3:
		p.destroyed = true
	}
	retirement := p.retire
	h.life.mu.Unlock()
	if retirement != nil && state == 3 {
		retirement.state.update(func(o *ProfileRetireObservation) { o.Retired = true; o.Native = NativeRetired; o.Error = nil })
	}
	h.wakeLifecycle()
}
