//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
int shim_create_private_browser(void* parent_hwnd, int x, int y, int w, int h,
                                const unsigned short* url, int url_len);
static int create_owned_browser(uint64_t epoch,uint64_t generation,int private_tab,uintptr_t parent,
 int x,int y,int w,int h,const unsigned short* url,int length) {
 if(generation)return shim_create_secure_profile(epoch,generation,(void*)parent,x,y,w,h,url,length);
 if(private_tab)return shim_create_private_browser((void*)parent,x,y,w,h,url,length);
 return shim_create_browser((void*)parent,x,y,w,h,url,length);
}
*/
import "C"
import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"
)

type CreationObservation struct {
	Key                                      BrowserKey
	Handle                                   Handle
	Created, Closed, EffectStarted, Terminal bool
	Error                                    error
}
type CreationTicket struct {
	state    retainedObservation[CreationObservation]
	dispatch *DispatchTicket
}

func (t *CreationTicket) Observe() (CreationObservation, <-chan struct{}) { return t.state.observe() }
func (t *CreationTicket) Dispatch() *DispatchTicket                       { return t.dispatch }
func (t *CreationTicket) Wait(ctx context.Context) (CreationObservation, error) {
	o, err := waitObservation(ctx, &t.state, func(o CreationObservation) bool { return o.Created || o.Closed || o.Error != nil })
	if err != nil {
		return o, err
	}
	return o, o.Error
}
func (h *Host) CreateBrowserTicket(ctx context.Context, url string, r Rect) *CreationTicket {
	return h.createOwnedBrowser(ctx, nil, ContentContext, url, r)
}
func (h *Host) CreateSecureBrowserWithProfile(ctx context.Context, profile *ProfileLease, url string, r Rect) *CreationTicket {
	lease, err := retainCookieProfile(profile)
	if err != nil {
		return &CreationTicket{state: retainedObservation[CreationObservation]{value: CreationObservation{Error: err}}}
	}
	if lease.group.host != h {
		lease.Release()
		return &CreationTicket{state: retainedObservation[CreationObservation]{value: CreationObservation{Error: errors.New("cef: profile belongs to another host")}}}
	}
	return h.createOwnedBrowser(ctx, lease, SecureContext, url, r)
}
func (h *Host) createOwnedBrowser(ctx context.Context, lease *ProfileLease, expected BrowserContext, url string, r Rect) *CreationTicket {
	t := &CreationTicket{}
	var key BrowserKey
	t.dispatch = h.Dispatch(ctx, DispatchContent, func() error {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		return checkInputGuard(ctx)
	}, func() error {
		var g SecureGeneration
		if lease != nil {
			g = lease.Generation()
		}
		parent := uintptr(h.opts.ParentHWND)
		if h.views {
			parent = uintptr(C.shim_views_window_handle())
		}
		u := utf16Units(url)
		var privateTab C.int
		if expected == PrivateContext {
			privateTab = 1
		}
		C.shim_lifecycle_capture_creation_begin()
		handle := Handle(C.create_owned_browser(C.uint64_t(h.life.epoch), C.uint64_t(g.token), privateTab, C.uintptr_t(parent),
			C.int(r.X), C.int(r.Y), C.int(r.W), C.int(r.H), u16ptr(u), C.int(len(u))))
		runtime.KeepAlive(u)
		var reservedHandle C.int
		token := uint64(C.shim_lifecycle_capture_creation_end(&reservedHandle))
		if token != 0 {
			key = BrowserKey{h.life.epoch, token, Handle(reservedHandle)}
		}
		t.state.update(func(o *CreationObservation) {
			o.Key = key
			o.Handle = key.handle
			o.EffectStarted = true
			o.Terminal = token == 0
		})
		if handle == 0 {
			cause := C.GoString(C.shim_creation_error())
			if cause == "private_context_unavailable" {
				return ErrPrivateContextUnavailable
			}
			return fmt.Errorf("cef: creation retained by host or refused: %s", cause)
		}
		if !key.Valid() {
			return errors.New("cef: created browser has no retained native identity")
		}
		t.state.update(func(o *CreationObservation) { o.Key = key; o.Handle = handle; o.EffectStarted = true })
		return nil
	})
	go h.observeCreation(t, lease, expected, &key)
	return t
}
func (h *Host) observeCreation(t *CreationTicket, lease *ProfileLease, expected BrowserContext, key *BrowserKey) {
	if lease != nil {
		defer lease.Release()
	}
	dispatch, err := t.dispatch.Wait(context.Background())
	if err != nil {
		t.state.update(func(o *CreationObservation) {
			o.Error = err
			o.EffectStarted = dispatch.EffectStarted
			if !dispatch.EffectStarted {
				o.Terminal = true
			}
		})
		if !key.Valid() {
			return
		}
	}
	var cleanup *CloseTicket
	for {
		h.life.mu.Lock()
		state := h.life.creations[*key]
		changed := h.life.changed
		h.life.mu.Unlock()
		if state.Closed {
			t.state.update(func(o *CreationObservation) { o.Closed = true; o.Terminal = true })
			return
		}
		if state.Created && err != nil && cleanup == nil {
			cleanup = h.CloseBrowser(context.Background(), *key, CleanupUnpresented)
		}
		if cleanup != nil {
			closed, _ := cleanup.Observe()
			if closed.Error != nil && !closed.EffectStarted && !closed.Declined && !closed.Closed {
				cleanup = nil
			}
		}
		if state.Created && err == nil {
			check := h.Dispatch(context.Background(), DispatchContent, h.browserGuard(*key), func() error {
				actual, err := h.contextReadbackOnHost(key.handle)
				if err != nil {
					return err
				}
				if actual.Context != expected || !actual.SameExpected || actual.SharesOtherStorage || !h.contextPathMatches(actual) {
					if expected == PrivateContext {
						return fmt.Errorf("%w: context isolation mismatch: %+v", ErrPrivateContextUnavailable, actual)
					}
					return errors.New("cef: created browser context isolation mismatch")
				}
				return nil
			})
			_, err = check.Wait(context.Background())
			if err != nil {
				cleanup = h.CloseBrowser(context.Background(), *key, CleanupUnpresented)
			}
			t.state.update(func(o *CreationObservation) { o.Created = err == nil; o.Error = err })
			if err == nil {
				return
			}
		}
		select {
		case <-changed:
		case <-time.After(50 * time.Millisecond):
			// Observe final envelope release; this never reissues native construction.
			_, _ = h.Dispatch(context.Background(), DispatchLifecycle, nil, func() error { C.shim_lifecycle_collect(); return nil }).Wait(context.Background())
		case <-h.doneCh:
			t.state.update(func(o *CreationObservation) {
				o.Closed = true
				o.Terminal = true
				if o.Error == nil {
					o.Error = ErrHostClosed
				}
			})
			return
		}
	}
}
