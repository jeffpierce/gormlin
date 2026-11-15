//go:build windows

package cef

import "C"

import "log/slog"

// Receipts from shim_popup_frame_windows.c: the plain Gormlin frame that
// hosts a page popup instead of Chrome's default popup window.

//export goCefPopupWindowPlaced
func goCefPopupWindowPlaced(openerHandle, popupID, x, y, outerW, outerH, clientW, clientH, dpi, features C.int) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.popup.window.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "opener_handle", int(openerHandle))
		return
	}
	h.log.Info("cef.popup.window.placed", "module", moduleBrowser, "receipt", true,
		"opener_handle", int(openerHandle), "popup_id", int(popupID),
		"x", int(x), "y", int(y), "outer_w", int(outerW), "outer_h", int(outerH),
		"client_w", int(clientW), "client_h", int(clientH), "dpi", int(dpi),
		"size_from_features", features&1 != 0, "position_from_features", features&2 != 0)
}

//export goCefPopupWindowAdopted
func goCefPopupWindowAdopted(openerHandle, browserID, matchedBy C.int) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.popup.window.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "opener_handle", int(openerHandle))
		return
	}
	how := map[int]string{1: "root_window", 2: "opener_pending_order", 3: "exact_lifecycle_popup_no_widget"}[int(matchedBy)]
	if how == "" {
		h.log.Warn("cef.popup.window.adopted", "module", moduleBrowser, "receipt", true,
			"opener_handle", int(openerHandle), "popup_browser_id", int(browserID),
			"matched_by", "none", "effect", "popup_has_no_gormlin_window")
		return
	}
	h.log.Info("cef.popup.window.adopted", "module", moduleBrowser, "receipt", true,
		"opener_handle", int(openerHandle), "popup_browser_id", int(browserID), "matched_by", how)
}

//export goCefPopupWindowClose
func goCefPopupWindowClose(openerHandle, browserID, outcome C.int) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.popup.window.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "opener_handle", int(openerHandle))
		return
	}
	what := map[int]string{1: "close_requested", 2: "teardown_in_progress", 3: "no_popup_window_destroyed",
		4: "pending_window_dropped", 5: "native_destroy_pending"}[int(outcome)]
	h.log.Info("cef.popup.window.close", "module", moduleBrowser, "receipt", true,
		"opener_handle", int(openerHandle), "popup_browser_id", int(browserID), "outcome", what)
}
