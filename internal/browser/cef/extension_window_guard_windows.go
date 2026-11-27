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
		}
		h.log.Warn("browser extension window guard failed", "module", moduleBrowser, "receipt", true,
			"source_browser_id", int(id), "cause", reason, "win32_error", uint32(cause))
	}
}
