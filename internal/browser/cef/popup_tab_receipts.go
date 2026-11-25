//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import "log/slog"

var (
	tabMatches = map[int]string{1: "shell_child", 2: "opener_pending_order"}
	tabCauses  = map[int]string{1: "shell_window_unavailable", 2: "pending_table_full",
		3: "webmcp_page_script_unavailable", 4: "tab_slot_allocation_failed", 5: "creation_aborted",
		6: "tab_slot_unavailable", 7: "opener_closed_before_creation", 8: "popup_adoption_failed", 9: "popup_refused"}
)

// popupRouting carries the disposition, explicit gesture, and frame attribution
// from the CEF request through reservation and adoption.
func popupRouting(routing C.int) (disposition int, gesture bool, source string) {
	source = "page"
	if routing&0x200 != 0 {
		source = "extension"
	}
	return int(routing & 0xff), routing&0x100 != 0, source
}

//export goCefPopupTabAdopted
func goCefPopupTabAdopted(handle, openerHandle, browserID, popupID, routing, matchedBy C.int, url *C.ushort, urlLen C.int) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.popup.tab.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "handle", int(handle))
		return
	}
	how := tabMatches[int(matchedBy)]
	disposition, gesture, source := popupRouting(routing)
	key, _ := h.BrowserKey(Handle(handle))
	var context BrowserContext
	var generation SecureGeneration
	actual, err := h.contextReadbackOnHost(Handle(handle)) // already on CEF UI
	if err == nil && key.Valid() && actual.SameExpected && !actual.SharesOtherStorage && h.contextPathMatches(actual) {
		if actual.Context == ContentContext {
			context = ContentContext
		} else if actual.Context == SecureContext {
			generation = SecureGeneration{epoch: key.epoch, token: uint64(C.shim_profile_for_browser(C.uint64_t(key.token)))}
			if generation.Valid() {
				context = SecureContext
			}
		}
	}
	// Unknown isolation is deliberately not projected as an ordinary tab. Its
	// exact key still lets the retained application owner close/reconcile it.
	h.dispatchEvent(Event{Handle: Handle(handle), Key: key, Kind: EventPopupTabAdopted, Popup: PopupInfo{
		BrowserID: int64(browserID), PopupID: int64(popupID), Disposition: disposition, UserGesture: gesture, Source: source,
		AsTab: true, OpenerHandle: Handle(openerHandle), MatchedBy: how, Context: context, Generation: generation, URL: decodeUTF16(url, urlLen)}})
}

//export goCefContentBoundsRefused
func goCefContentBoundsRefused(handle C.int) {
	if h := getActiveHost(); h != nil {
		h.log.Debug("browser content bounds refused", "module", moduleBrowser, "receipt", true,
			"native_handle", int(handle), "cause", "bounds_owned_by_browser_stage")
	}
}

//export goCefPopupTabFailed
func goCefPopupTabFailed(handle, openerHandle, popupID, routing, cause C.int, detail *C.char) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.popup.tab.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "opener_handle", int(openerHandle))
		return
	}
	disposition, gesture, source := popupRouting(routing)
	causeDetail := C.GoString(detail)
	reason := tabCauses[int(cause)]
	if cause == 9 {
		reason = causeDetail
	}
	h.log.Info("browser popup decision", "module", moduleBrowser, "receipt", true,
		"outcome", "refused", "opener_handle", int(openerHandle), "popup_id", int(popupID),
		"reserved_handle", int(handle), "tab_id", "", "source", source,
		"user_gesture", gesture, "disposition", DispositionName(disposition), "cause", reason, "detail", causeDetail)
}
