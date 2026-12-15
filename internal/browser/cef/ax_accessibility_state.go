//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import "context"

// holdPlatformAccessibility enables CEF platform accessibility for one native
// read. Reads of the same browser share the enabled state: the count is taken
// before the enable is queued, and the restore re-checks it on the UI thread,
// so a read that finishes never turns accessibility off under another read.
func (h *Host) holdPlatformAccessibility(ctx context.Context, requestID int32, handle Handle) error {
	state := &h.axReads
	state.mu.Lock()
	if state.enabled == nil {
		state.enabled = make(map[Handle]axHold)
	}
	hold, exists := state.enabled[handle]
	if !exists && len(state.enabled) >= maxAXReads {
		state.mu.Unlock()
		return &ReadError{Code: "busy", Cause: "native accessibility restore limit reached"}
	}
	hold.readers++
	state.enabled[handle] = hold
	holders := hold.readers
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
			h.dropPlatformAccessibilityHold(0, handle)
		} else {
			h.releasePlatformAccessibility(requestID, handle)
		}
		return err
	}
	return nil
}

// Each admitted handle reserves one cleanup slot until the UI consumes it.
// A zero request ID drops a refused enable without requesting a new restore.
func (h *Host) dropPlatformAccessibilityHold(requestID int32, handle Handle) int {
	state := &h.axReads
	state.mu.Lock()
	defer state.mu.Unlock()
	hold := state.enabled[handle]
	hold.readers--
	if hold.readers == 0 && hold.restoreID == 0 {
		if requestID == 0 {
			delete(state.enabled, handle)
			return 0
		}
		hold.restoreID = requestID
		state.restores <- handle
	}
	state.enabled[handle] = hold
	return hold.readers
}

func (h *Host) releasePlatformAccessibility(requestID int32, handle Handle) {
	if remaining := h.dropPlatformAccessibilityHold(requestID, handle); remaining > 0 {
		h.log.Info("cef.ax.accessibility_state_kept", "module", moduleBrowser, "receipt", true,
			"request_id", requestID, "handle", handle, "state", "enabled", "holders", remaining,
			"cause", "concurrent_native_read_in_flight")
	}
}

// Only the UI thread consumes restores. A reader arriving after this check
// must still pass its enable through the same thread before inspecting.
func (h *Host) restorePlatformAccessibility(handle Handle) {
	state := &h.axReads
	state.mu.Lock()
	hold := state.enabled[handle]
	requestID := hold.restoreID
	if hold.readers == 0 {
		delete(state.enabled, handle)
	} else {
		hold.restoreID = 0
		state.enabled[handle] = hold
	}
	state.mu.Unlock()
	if hold.readers > 0 {
		h.log.Info("cef.ax.accessibility_state_kept", "module", moduleBrowser, "receipt", true,
			"request_id", requestID, "handle", handle, "state", "enabled", "holders", hold.readers,
			"cause", "native_read_started_before_restore")
		return
	}
	outcome := int(C.shim_ax_set_accessibility_state(C.int(handle), C.int(0)))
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
