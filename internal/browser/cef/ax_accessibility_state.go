//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"time"
)

func (h *Host) restorePlatformAccessibilityDefault(requestID int32, handle Handle) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var outcome C.int
	err := h.DoContext(ctx, func() error {
		outcome = C.shim_ax_set_accessibility_state(C.int(handle), C.int(0))
		return nil
	})
	if err != nil {
		h.log.Warn("cef.ax.accessibility_state_restore_failed", "module", moduleBrowser, "receipt", true,
			"request_id", requestID, "handle", handle, "state", "default",
			"cause", "cef_state_default_dispatch", "error", err.Error())
		return
	}
	if outcome != 0 {
		h.log.Warn("cef.ax.accessibility_state_restore_failed", "module", moduleBrowser, "receipt", true,
			"request_id", requestID, "handle", handle, "state", "default",
			"cause", "cef_state_default_refused", "outcome", int(outcome))
		return
	}
	h.log.Info("cef.ax.accessibility_state_restored", "module", moduleBrowser, "receipt", true,
		"request_id", requestID, "handle", handle, "state", "default",
		"cause", "read_complete_or_error", "outcome", "observed")
}
