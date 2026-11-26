//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

// SetPrivatePopupPolicy supplies the live operator setting. The reader runs
// inside CEF's UI callback and must only read a published config snapshot.
func (h *Host) SetPrivatePopupPolicy(blocked func() bool) {
	h.life.privatePopupPolicy.Store(&blocked)
}

//export goCefPrivatePopupPolicy
func goCefPrivatePopupPolicy(handle C.int, url *C.ushort, length C.int) C.int {
	h := getActiveHost()
	if h == nil {
		return 1
	}
	if policy := h.life.privatePopupPolicy.Load(); policy != nil && *policy != nil && (*policy)() {
		goCefPrivatePopupOutcome(handle, url, length, nil)
		return 1
	}
	return 0
}

//export goCefPrivatePopupOutcome
func goCefPrivatePopupOutcome(handle C.int, url *C.ushort, length C.int, reason *C.char) {
	h := getActiveHost()
	if h == nil {
		return
	}
	cause := "user_setting"
	if reason != nil {
		cause = C.GoString(reason)
	}
	key, _ := h.BrowserKey(Handle(handle))
	h.dispatchEvent(Event{Kind: EventPrivatePopupOutcome, Handle: Handle(handle), Key: key,
		Popup: PopupInfo{Cause: cause, URL: decodeUTF16(url, length)}})
}
