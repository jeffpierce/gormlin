//go:build windows || darwin

package cef

import "C"

import "log/slog"

// Receipts from shim_popup_tab_windows.c: a page's tab-disposition popup that
// CEF creates at the stage and the shim adopts as a Gormlin tab.

var (
	tabMatches = map[int]string{1: "root_shell", 2: "opener_pending_order", 3: "no_pending_request"}
	tabCauses  = map[int]string{1: "shell_window_unavailable", 2: "pending_table_full",
		3: "webmcp_page_script_unavailable", 4: "tab_slot_allocation_failed", 5: "creation_aborted",
		6: "tab_slot_unavailable", 7: "opener_closed_before_creation"}
)

//export goCefPopupTabAdopted
func goCefPopupTabAdopted(handle, openerHandle, browserID, popupID, disposition, matchedBy C.int, url *C.ushort, urlLen C.int) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.popup.tab.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "handle", int(handle))
		return
	}
	how := tabMatches[int(matchedBy)]
	args := []any{"module", moduleBrowser, "receipt", true, "handle", int(handle),
		"opener_handle", int(openerHandle), "popup_browser_id", int(browserID), "popup_id", int(popupID),
		"route", "tab_adopted", "disposition", DispositionName(int(disposition)), "matched_by", how}
	if matchedBy == 3 {
		h.log.Warn("cef.popup.tab_adopted", append(args, "cause", "shell_child_without_tab_request")...)
	} else {
		h.log.Info("cef.popup.tab_adopted", args...)
	}
	h.dispatchEvent(Event{Handle: Handle(handle), Kind: EventPopupTabAdopted, Popup: PopupInfo{
		BrowserID: int64(browserID), PopupID: int64(popupID), Disposition: int(disposition),
		AsTab: true, OpenerHandle: Handle(openerHandle), MatchedBy: how, URL: decodeUTF16(url, urlLen)}})
}

//export goCefPopupTabFailed
func goCefPopupTabFailed(handle, openerHandle, popupID, cause C.int, detail *C.char) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.popup.tab.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "opener_handle", int(openerHandle))
		return
	}
	args := []any{"module", moduleBrowser, "receipt", true, "handle", int(handle),
		"opener_handle", int(openerHandle), "popup_id", int(popupID), "route", "tab_adopted",
		"cause", tabCauses[int(cause)]}
	if d := C.GoString(detail); d != "" {
		args = append(args, "detail", d)
	}
	switch cause {
	case 5, 7:
		h.log.Info("cef.popup.tab_released", append(args, "effect", "reserved_tab_slot_freed")...)
	case 6:
		h.log.Error("cef.popup.tab_adoption_failed", append(args, "effect", "popup_left_untracked_under_shell")...)
	default:
		h.log.Warn("cef.popup.tab_refused", append(args, "effect", "popup_not_created")...)
	}
}
