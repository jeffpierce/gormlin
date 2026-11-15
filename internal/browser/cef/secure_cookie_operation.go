//go:build windows || darwin || linux

package cef

/*
#include <stdint.h>
#include "shim.h"
extern int shim_profile_cookie_open(uint64_t,uint64_t,uint64_t);
extern void shim_profile_cookie_root_release(uint64_t);
extern int shim_profile_cookie_allowed(uint64_t,uint64_t,int);
*/
import "C"

import (
	"context"
	"errors"
	"time"
)

// This final-body owner includes deferred C root release and result tails. It
// is not native shutdown admission and is registered before the worker starts.
func (h *Host) startCookieOperation(ctx context.Context, r *cookieRequest, admission DispatchAdmission, effect func() error) {
	if h == nil {
		r.fail(errors.New("cef: cookie host unavailable"))
		r.nativeReleased()
		return
	}
	finish := h.life.dispatchBodies.retain()
	go func() { defer finish(); h.runCookieOperation(ctx, r, admission, effect) }()
}

func (h *Host) runCookieOperation(ctx context.Context, r *cookieRequest, admission DispatchAdmission, effect func() error) {
	r.mu.Lock()
	done := r.settled
	profile := r.profile
	r.mu.Unlock()
	if done {
		return
	}
	if h == nil || profile == nil || profile.group.host != h {
		r.fail(errors.New("cef: cookie profile belongs to another host"))
		r.nativeReleased()
		return
	}
	epoch, generation := profile.nativeIdentity()
	opened := 0
	guard := func() error {
		importing := 0
		if r.importing {
			importing = 1
		}
		if C.shim_profile_cookie_allowed(C.uint64_t(epoch), C.uint64_t(generation), C.int(importing)) == 0 {
			return errors.New("cef: secure cookie generation admission refused")
		}
		return nil
	}
	ticket := h.Dispatch(ctx, admission, guard, func() error {
		opened = int(C.shim_profile_cookie_open(C.uint64_t(epoch), C.uint64_t(generation), C.uint64_t(r.id)))
		if opened != 1 {
			return errors.New("cef: exact secure cookie manager unavailable")
		}
		return nil
	})
	r.mu.Lock()
	r.dispatch = ticket
	r.notifyLocked()
	r.mu.Unlock()
	_, err := ticket.Wait(context.Background())
	if opened == 0 {
		r.fail(err)
		r.nativeReleased()
		return
	}
	defer h.releaseCookieRoot(r)
	if err != nil {
		r.fail(err)
		return
	}
	for {
		r.mu.Lock()
		ready, settled, changed := r.ready, r.readySettled, r.changed
		r.mu.Unlock()
		if settled {
			if !ready {
				r.fail(errors.New("cef: secure cookie manager initialization failed"))
				return
			}
			break
		}
		select {
		case <-ctx.Done():
			r.fail(ctx.Err())
			return
		case <-changed:
		}
	}
	ticket = h.Dispatch(ctx, admission, guard, effect)
	r.mu.Lock()
	r.dispatch = ticket
	r.notifyLocked()
	r.mu.Unlock()
	_, err = ticket.Wait(context.Background())
	r.finishDispatch(err)
}

func (h *Host) releaseCookieRoot(r *cookieRequest) {
	for {
		// This is only an idempotent owned ref release, never replay of import,
		// export or browser close. A failed queue post keeps the operation owner.
		release := h.Dispatch(context.Background(), DispatchLifecycle, nil, func() error {
			C.shim_profile_cookie_root_release(C.uint64_t(r.id))
			return nil
		})
		o, err := release.Wait(context.Background())
		if err == nil {
			r.rootReleaseSettled()
			return
		}
		r.mu.Lock()
		r.nativeError = err
		r.notifyLocked()
		r.mu.Unlock()
		if o.ExecutionClaimed || o.EffectStarted {
			return
		} // retain uncertainty; never replay it
		time.Sleep(time.Second) // bounded retry of a proven no-start post
	}
}
