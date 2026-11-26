//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"log/slog"
)

//export goCefExtensionHookStatus
func goCefExtensionHookStatus(installed C.int) {
	if h := getActiveHost(); h != nil {
		cause := "custom_cef_hook_missing_or_incompatible"
		if installed != 0 {
			cause = "cef_extension_create_hook_registered"
		}
		h.log.Info("browser extension create hook", "module", moduleBrowser, "receipt", true,
			"installed", installed != 0, "cause", cause)
	}
}

//export goCefExtensionCreated
func goCefExtensionCreated(extension, api *C.char, handle, browser, tab, window, background C.int, outcome, cause, url *C.char) {
	h := getActiveHost()
	log := slog.Default()
	if h != nil {
		log = h.log
	}
	id, route := C.GoString(extension), C.GoString(api)
	result, reason := C.GoString(outcome), C.GoString(cause)
	if result == "adopted" && h == nil {
		result, reason = "refused", "browser_host_unavailable"
	}
	if result != "adopted" {
		log.Info("browser extension create decision", "module", moduleBrowser, "receipt", true,
			"extension_id", id, "api", route, "outcome", result, "cause", reason,
			"tab_id", int(tab), "window_id", int(window), "cef_browser_id", int(browser))
		return
	}
	native := Handle(handle)
	key, _ := h.BrowserKey(native)
	var browserContext BrowserContext
	actual, err := h.contextReadbackOnHost(native)
	if err == nil && actual.Context == ContentContext && actual.SameExpected &&
		!actual.SharesOtherStorage && h.contextPathMatches(actual) {
		browserContext = ContentContext
	}
	disposition := DispositionNewForegroundTab
	if background != 0 {
		disposition = DispositionNewBackgroundTab
	}
	delivered := h.dispatchEvent(Event{Handle: native, Key: key, Kind: EventPopupTabAdopted, Popup: PopupInfo{
		BrowserID: int64(browser), Source: "extension", Disposition: disposition, AsTab: true,
		MatchedBy: "extension_create_hook", Context: browserContext, URL: C.GoString(url),
		ExtensionID: id, ExtensionAPI: route, ExtensionTabID: int(tab), ExtensionWindowID: int(window),
	}})
	if !delivered {
		log.Info("browser extension create decision", "module", moduleBrowser, "receipt", true,
			"extension_id", id, "api", route, "outcome", "refused", "cause", "tab_projection_queue_full",
			"tab_id", int(tab), "window_id", int(window), "cef_browser_id", int(browser))
		go h.CloseBrowser(context.Background(), key, CloseVisible)
	}
}
