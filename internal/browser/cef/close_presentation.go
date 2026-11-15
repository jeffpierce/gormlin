//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
static int close_presentation_allowed(uint64_t epoch,uint64_t attempt,int handle) {
 shim_lifecycle_snapshot_t s;shim_lifecycle_snapshot(&s);
 return s.epoch==epoch && s.attempt==attempt && s.phase==SHIM_LIFE_CLOSING &&
  !s.declined && !s.shell_permitted && shim_lifecycle_browser_key(handle)!=0;
}
*/
import "C"
import (
	"context"
	"errors"
)

type closePresentationKey struct{}

// ClosePresentationContext grants presentation only, to existing exact keys.
// The captured attempt is revoked at Stay, replacement or native shutdown.
// It grants no creation, navigation, content execution or input ownership.
func (h *Host) ClosePresentationContext(ctx context.Context) (context.Context, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	h.life.mu.Lock()
	a := h.life.attempt
	h.life.mu.Unlock()
	if a == nil {
		return ctx, errors.New("cef: no current shutdown presentation attempt")
	}
	ctx = context.WithValue(ctx, closePresentationKey{}, a)
	return ctx, h.ValidateClosePresentationContext(ctx)
}

// ValidateClosePresentationContext is a memory-only admission observation for
// a captured presentation feed. It does not confer general work admission or
// replace the exact native attempt/key checks at the eventual UI effect.
func (h *Host) ValidateClosePresentationContext(ctx context.Context) error {
	if ctx == nil || h == nil {
		return ErrCloseDeclined
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a, _ := ctx.Value(closePresentationKey{}).(*ShutdownAttempt)
	if h.ValidateShutdownAttempt(a) != nil || h.life.phase.Load() != 1 {
		return ErrCloseDeclined
	}
	a.stepMu.Lock()
	permit := a.permitRequested
	a.stepMu.Unlock()
	o, _ := a.Observe()
	if permit || o.Declined || o.ShellPermitted || o.NativeCallEntered || o.NativeReturned {
		return ErrCloseDeclined
	}
	return nil
}

func (h *Host) presentationDispatch(ctx context.Context, key BrowserKey, guards ...func() error) (DispatchAdmission, func() error) {
	guards = append([]func() error{func() error { return checkInputGuard(ctx) }}, guards...)
	var a *ShutdownAttempt
	if ctx != nil {
		a, _ = ctx.Value(closePresentationKey{}).(*ShutdownAttempt)
	}
	if a == nil {
		return DispatchContent, h.browserGuard(key, guards...)
	}
	return DispatchLifecycle, func() error {
		if err := h.ValidateClosePresentationContext(ctx); err != nil {
			return err
		}
		if !key.Valid() || key.epoch != h.life.epoch ||
			uint64(C.shim_lifecycle_browser_key(C.int(key.handle))) != key.token ||
			C.close_presentation_allowed(C.uint64_t(a.id.epoch), C.uint64_t(a.id.sequence), C.int(key.handle)) == 0 {
			return ErrCloseTargetGone
		}
		for _, guard := range guards {
			if guard != nil {
				if err := guard(); err != nil {
					return err
				}
			}
		}
		return nil
	}
}
