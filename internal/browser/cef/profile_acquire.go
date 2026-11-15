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

type ProfileAcquireObservation struct {
	Generation SecureGeneration
	Ready      bool
	Native     NativeOwnership
	Error      error
}
type ProfileAcquireTicket struct {
	state           retainedObservation[ProfileAcquireObservation]
	mu              sync.Mutex
	lease           *ProfileLease
	released, taken bool
	dispatch        *DispatchTicket
}

func (t *ProfileAcquireTicket) Observe() (ProfileAcquireObservation, <-chan struct{}) {
	return t.state.observe()
}
func (t *ProfileAcquireTicket) Wait(ctx context.Context) (ProfileAcquireObservation, error) {
	o, err := waitObservation(ctx, &t.state, func(o ProfileAcquireObservation) bool { return o.Ready || o.Error != nil })
	if err != nil {
		return o, err
	}
	return o, o.Error
}
func (t *ProfileAcquireTicket) TakeLease() (*ProfileLease, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	o, _ := t.Observe()
	if t.released || t.taken {
		return nil, errors.New("cef: profile result already transferred or released")
	}
	if !o.Ready || t.lease == nil {
		if o.Error != nil {
			return nil, o.Error
		}
		return nil, errors.New("cef: profile not ready")
	}
	t.taken = true
	p := t.lease
	t.lease = nil
	return p, nil
}
func (t *ProfileAcquireTicket) Release() {
	t.mu.Lock()
	t.released = true
	p := t.lease
	t.lease = nil
	t.mu.Unlock()
	if p != nil {
		p.Release()
	}
}
func (h *Host) PrepareSecureProfile(ctx context.Context) *ProfileAcquireTicket {
	return h.acquireProfile(ctx, SecureGeneration{}, BrowserKey{}, true)
}
func (h *Host) AcquireSecureProfile(ctx context.Context, g SecureGeneration) *ProfileAcquireTicket {
	return h.acquireProfile(ctx, g, BrowserKey{}, false)
}
func (h *Host) AcquireProfile(ctx context.Context, key BrowserKey) *ProfileAcquireTicket {
	return h.acquireProfile(ctx, SecureGeneration{}, key, false)
}
func (h *Host) acquireProfile(ctx context.Context, g SecureGeneration, key BrowserKey, prepare bool) *ProfileAcquireTicket {
	h.initLifecycle()
	t := &ProfileAcquireTicket{}
	t.state.value.Native = NativePending
	admission := DispatchLifecycle
	if prepare {
		admission = DispatchContent
	}
	t.dispatch = h.Dispatch(ctx, admission, nil, func() error {
		if key.Valid() {
			current, ok := h.BrowserKey(key.Handle())
			if !ok || current != key {
				return ErrCloseTargetGone
			}
			g = SecureGeneration{h.life.epoch, uint64(C.shim_profile_for_browser(C.uint64_t(key.token)))}
		}
		if !prepare && (!g.Valid() || g.epoch != h.life.epoch) {
			return errors.New("cef: invalid secure generation")
		}
		flag := 0
		if prepare {
			flag = 1
		}
		generation := uint64(C.shim_profile_acquire(C.uint64_t(h.life.epoch), C.uint64_t(g.token), C.int(flag)))
		if generation == 0 {
			return errors.New("cef: exact profile acquisition refused")
		}
		g = SecureGeneration{h.life.epoch, generation}
		p := &ProfileLease{group: &profileLeaseGroup{host: h, generation: g, refs: 1}}
		t.mu.Lock()
		abandoned := t.released
		if !abandoned {
			t.lease = p
		}
		t.mu.Unlock()
		if abandoned {
			p.Release()
		}
		t.state.update(func(o *ProfileAcquireObservation) { o.Generation = g })
		return nil
	})
	go func() {
		_, err := t.dispatch.Wait(context.Background())
		if err != nil {
			t.state.update(func(o *ProfileAcquireObservation) { o.Error = err })
			return
		}
		for {
			h.life.mu.Lock()
			p := h.profileState(g)
			ready, dead := p.ready, p.destroyed
			changed := h.life.changed
			h.life.mu.Unlock()
			if ready != 0 || dead {
				t.state.update(func(o *ProfileAcquireObservation) {
					o.Ready = ready == 1 && !dead
					if !o.Ready {
						o.Error = errors.New("cef: profile initialization failed")
					}
				})
				if ready != 1 || dead {
					t.Release()
				}
				return
			}
			select {
			case <-changed:
			case <-h.doneCh:
				t.Release()
				t.state.update(func(o *ProfileAcquireObservation) { o.Error = ErrHostClosed })
				return
			}
		}
	}()
	return t
}
