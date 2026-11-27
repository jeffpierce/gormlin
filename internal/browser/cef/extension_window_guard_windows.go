//go:build windows

package cef

/*
#include <windows.h>
#include "shim_extension_window_win.h"
*/
import "C"

//export goCefExtensionWindowGuardFailed
func goCefExtensionWindowGuardFailed(id, operation C.int, cause C.ulong) {
	if h := getActiveHost(); h != nil {
		reason := "win32_guard_unavailable"
		switch operation {
		case C.SHIM_EXTENSION_GUARD_OWNED_WINDOW:
			reason = "win32_owned_window_observation_failed"
		case C.SHIM_EXTENSION_GUARD_STOP:
			reason = "win32_guard_unhook_failed"
		case C.SHIM_EXTENSION_GUARD_DETACH:
			reason = "win32_guard_detach_failed"
		}
		h.log.Warn("browser extension window guard failed", "module", moduleBrowser, "receipt", true,
			"source_browser_id", int(id), "cause", reason, "win32_error", uint32(cause))
	}
}

//export goCefExtensionWindowVisibilityClosed
func goCefExtensionWindowVisibilityClosed(id C.int, visibility *C.shim_extension_visibility_t) {
	if h := getActiveHost(); h != nil {
		h.log.Info("browser extension window visibility closed", "module", moduleBrowser, "receipt", true,
			"source_browser_id", int(id), "native_visibility_sample", "last_hwnd_destroyed",
			"window_count", int(visibility.window_count), "visible_ms", int(visibility.visible_ms),
			"first_show_tick_ms", uint64(visibility.first_show_tick_ms), "native_visibility_observed", visibility.native_visibility_observed != 0,
			"blocked_show_count", int(visibility.blocked_show_count), "blocked_focus_count", int(visibility.blocked_focus_count))
	}
}
