//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_context_kind.h"
*/
import "C"

// capturePopupIdentity runs synchronously in the native popup callback, before
// a close callback can remove its exact census/context owner.
func capturePopupIdentity(ev *Event) {
	switch ev.Kind {
	case EventPopupOpened, EventPopupAddress, EventPopupTitle, EventPopupClosed:
	default:
		return
	}
	var epoch, token, profile C.uint64_t
	var kind C.int
	valid := C.shim_popup_identity(C.int(ev.Popup.BrowserID), &epoch, &token, &profile, &kind) != 0
	ev.Key = BrowserKey{epoch: uint64(epoch), token: uint64(token)}
	if !valid {
		return
	}
	switch kind {
	case C.SHIM_CONTEXT_CONTENT:
		ev.Popup.Context = ContentContext
	case C.SHIM_CONTEXT_PRIVATE:
		ev.Popup.Context = PrivateContext
	case C.SHIM_CONTEXT_SECURE:
		ev.Popup.Context = SecureContext
		ev.Popup.Generation = SecureGeneration{epoch: uint64(epoch), token: uint64(profile)}
	}
}
