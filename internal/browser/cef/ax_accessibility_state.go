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

// holdPlatformAccessibility enables CEF platform accessibility for one native
// read. Reads of the same browser share the enabled state: the count is taken
// before the enable is queued, and the restore re-checks it on the UI thread,
// so a read that finishes never turns accessibility off under another read.
func (h *Host) holdPlatformAccessibility(ctx context.Context, requestID int32, handle Handle) error {
	state := &h.axReads
	state.mu.Lock()
	if state.enabled == nil {
		state.enabled = make(map[Handle]int)
	}
	state.enabled[handle]++
	holders := state.enabled[handle]
	state.mu.Unlock()
	if holders > 1 {
		h.log.Info("cef.ax.accessibility_state_shared", "module", moduleBrowser, "receipt", true,
			"request_id", requestID, "handle", handle, "holders", holders,
			"cause", "concurrent_native_read_same_browser")
	}
	if err := h.enablePlatformAccessibility(ctx, handle); err != nil {
		// A cancelled dispatch can be the last holder after another reader
		// left accessibility on for us. Only a native target refusal tells
		// us there is no readable browser left to restore.
		if _, refused := err.(*ReadError); refused {
			h.dropPlatformAccessibilityHold(handle)
		} else {
			h.releasePlatformAccessibility(requestID, handle)
		}
		return err
	}
	return nil
}

func (h *Host) dropPlatformAccessibilityHold(handle Handle) int {
	state := &h.axReads
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.enabled[handle] <= 1 {
		delete(state.enabled, handle)
		return 0
	}
	state.enabled[handle]--
	return state.enabled[handle]
}

func (h *Host) platformAccessibilityHolders(handle Handle) int {
	state := &h.axReads
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.enabled[handle]
}

// releasePlatformAccessibility ends one read's hold and restores CEF's default
// accessibility state only when no other read of that browser still holds it.
func (h *Host) releasePlatformAccessibility(requestID int32, handle Handle) {
	if remaining := h.dropPlatformAccessibilityHold(handle); remaining > 0 {
		h.log.Info("cef.ax.accessibility_state_kept", "module", moduleBrowser, "receipt", true,
			"request_id", requestID, "handle", handle, "state", "enabled", "holders", remaining,
			"cause", "concurrent_native_read_in_flight")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	var outcome C.int
	skipped := false
	ticket := h.Dispatch(ctx, DispatchOrdinary, nil, func() error {
		// Re-checked on the UI thread: a read that took a hold after the
		// count reached zero has its enable queued behind this closure.
		if h.platformAccessibilityHolders(handle) > 0 {
			skipped = true
			return nil
		}
		outcome = C.shim_ax_set_accessibility_state(C.int(handle), C.int(0))
		return nil
	})
	// Enqueue before returning, but never extend the caller's read deadline
	// by the cleanup budget. Only the UI thread touches the native browser.
	go func() {
		defer cancel()
		if _, err := ticket.Wait(ctx); err != nil {
			h.log.Warn("cef.ax.accessibility_state_restore_failed", "module", moduleBrowser, "receipt", true,
				"request_id", requestID, "handle", handle, "state", "default",
				"cause", "cef_state_default_dispatch", "error", err.Error())
			return
		}
		h.logAXRestore(requestID, handle, skipped, int(outcome))
	}()
}

func (h *Host) logAXRestore(requestID int32, handle Handle, skipped bool, outcome int) {
	if skipped {
		h.log.Info("cef.ax.accessibility_state_kept", "module", moduleBrowser, "receipt", true,
			"request_id", requestID, "handle", handle, "state", "enabled",
			"cause", "native_read_started_before_restore")
		return
	}
	if outcome != 0 {
		h.log.Warn("cef.ax.accessibility_state_restore_failed", "module", moduleBrowser, "receipt", true,
			"request_id", requestID, "handle", handle, "state", "default",
			"cause", "cef_state_default_refused", "outcome", outcome)
		return
	}
	h.log.Info("cef.ax.accessibility_state_restored", "module", moduleBrowser, "receipt", true,
		"request_id", requestID, "handle", handle, "state", "default",
		"cause", "read_complete_or_error", "outcome", "observed")
}
