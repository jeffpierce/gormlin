//go:build ceftrustedinput && windows

package cef

/*
#include "shim.h"
*/
import "C"

import "context"

func (h *Host) SetPlatformAccessibilityForWitness(ctx context.Context, handle Handle, enabled bool) error {
	state := C.int(2) // cef_state_t STATE_DISABLED
	if enabled {
		state = C.int(1) // cef_state_t STATE_ENABLED
	}
	var outcome C.int
	if err := h.DoContext(ctx, func() error {
		outcome = C.shim_ax_set_accessibility_state(C.int(handle), state)
		return nil
	}); err != nil {
		return err
	}
	if outcome != 0 {
		return mapAXEnableOutcome(int(outcome))
	}
	return nil
}

func (h *Host) RestorePlatformAccessibilityDefaultForWitness(ctx context.Context, handle Handle) error {
	var outcome C.int
	if err := h.DoContext(ctx, func() error {
		outcome = C.shim_ax_set_accessibility_state(C.int(handle), C.int(0))
		return nil
	}); err != nil {
		return err
	}
	if outcome != 0 {
		return mapAXEnableOutcome(int(outcome))
	}
	return nil
}
