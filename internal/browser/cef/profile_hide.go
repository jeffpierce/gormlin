//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"
import (
	"context"
	"fmt"
	"time"
)

// SecureHideStep is how often HideSecureProfile asks again for a window not yet confirmed off screen (one not yet
// bound to its native window, or one the platform did not confirm).
const SecureHideStep = 50 * time.Millisecond

// FenceSecureProfile publishes the native show fence without a UI dispatch.
// The caller owns the generation and follows with HideSecureProfile.
func (h *Host) FenceSecureProfile(g SecureGeneration) {
	if g.Valid() {
		C.shim_profile_fence(C.uint64_t(g.token))
	}
}

// HideSecureProfile takes every native window of the secure generation off screen, popups and DevTools included,
// and keeps the windows it opens later off screen too. It returns once the platform confirms each window off
// screen; a window still unconfirmed when ctx ends makes the error, with the counts. A generation with no window
// left is hidden.
func (h *Host) HideSecureProfile(ctx context.Context, g SecureGeneration) (hidden int, err error) {
	if !g.Valid() {
		return 0, fmt.Errorf("cef: invalid secure generation")
	}
	for {
		var confirmed, unconfirmed C.uint
		_, err := h.Dispatch(ctx, DispatchLifecycle, nil, func() error {
			if g.epoch != h.life.epoch {
				return fmt.Errorf("cef: secure generation from another engine run")
			}
			confirmed = C.shim_profile_hide(C.uint64_t(g.token), &unconfirmed)
			return nil
		}).Wait(ctx)
		if err != nil {
			return int(confirmed), err
		}
		if unconfirmed == 0 {
			return int(confirmed), nil
		}
		select {
		case <-ctx.Done():
			return int(confirmed), fmt.Errorf("cef: %d secure window(s) not confirmed off screen, %d confirmed: %w",
				int(unconfirmed), int(confirmed), ctx.Err())
		case <-time.After(SecureHideStep):
		}
	}
}
