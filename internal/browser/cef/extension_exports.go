//go:build windows || darwin || linux

package cef

// extension_exports.go -- C-to-Go callbacks of the extension control channel.
// They run on the CEF UI thread and must not block.

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"fmt"
	"time"
)

const extReinitTimeout = 15 * time.Second

//export goCefExtResult
func goCefExtResult(handle C.int, callID *C.ushort, callLen C.int, ok C.int,
	payload *C.ushort, payloadLen C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	id := decodeUTF16(callID, callLen)
	x := extControl
	if id == "" {
		h.log.Warn("cef.extensions.result_rejected", "effect", "extension_result_ignored", "module", moduleBrowser,
			"handle", int(handle), "cause", "malformed extension result message")
		return
	}
	if id == "event" {
		x.mu.Lock()
		fn := x.onChange
		x.mu.Unlock()
		h.log.Debug("cef.extensions.chrome_event", "module", moduleBrowser, "handle", int(handle))
		if fn != nil {
			fn()
		}
		return
	}
	x.mu.Lock()
	reply := x.pending[id]
	x.mu.Unlock()
	if reply == nil {
		// The caller already gave up on this call (timeout or cancel).
		h.log.Debug("cef.extensions.late_result", "module", moduleBrowser,
			"handle", int(handle), "call_id", id)
		return
	}
	select {
	case reply <- extReply{ok: ok != 0, payload: decodeUTF16(payload, payloadLen)}:
	default:
	}
}

//export goCefExtLoaded
func goCefExtLoaded(handle C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	x := extControl
	x.mu.Lock()
	if len(x.loaded) >= extMaxLoaded {
		x.loaded = make(map[Handle]bool)
	}
	x.loaded[Handle(handle)] = true
	reinit := x.handle == Handle(handle)
	x.mu.Unlock()
	select {
	case x.loadWake <- struct{}{}:
	default:
	}
	h.log.Debug("cef.extensions.page_loaded", "module", moduleBrowser,
		"handle", int(handle), "reinit", reinit)
	if reinit {
		go h.extReinit(Handle(handle))
	}
}

//export goCefExtLoadError
func goCefExtLoadError(handle, code C.int, text *C.ushort, textLen C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	cause := fmt.Sprintf("Chrome refused to load chrome://extensions: error %d %s", int(code), decodeUTF16(text, textLen))
	x := extControl
	x.mu.Lock()
	x.loadErr[Handle(handle)] = cause
	x.mu.Unlock()
	select {
	case x.loadWake <- struct{}{}:
	default:
	}
	h.log.Warn("cef.extensions.page_load_error", "effect", "extension_page_not_loaded", "module", moduleBrowser,
		"handle", int(handle), "code", int(code), "cause", cause)
}

// extReinit repeats the page setup after a later load of the control page (a
// reload or navigation replaced its document, and with it the change listener).
func (h *Host) extReinit(handle Handle) {
	ctx, cancel := context.WithTimeout(context.Background(), extReinitTimeout)
	defer cancel()
	if _, err := h.extRun(ctx, handle, extInit); err != nil {
		h.log.Warn("cef.extensions.control.reinit_failed", "effect", "extension_changes_may_not_be_observed", "module", moduleBrowser,
			"handle", int(handle), "error", err)
		return
	}
	h.log.Info("cef.extensions.control.reinit", "module", moduleBrowser, "receipt", true,
		"handle", int(handle))
}

//export goCefExtDialog
func goCefExtDialog(handle C.int, mode C.int, supplied C.int, expired C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	if supplied == 0 {
		h.log.Warn("cef.extensions.folder_dialog_unanswered", "effect", "folder_dialog_not_answered", "module", moduleBrowser,
			"handle", int(handle), "mode", int(mode), "arm_expired", expired != 0,
			"cause", "the extension page opened a dialog that is not an armed open-folder chooser")
		return
	}
	h.log.Info("cef.extensions.folder_dialog", "module", moduleBrowser, "receipt", true,
		"handle", int(handle), "mode", int(mode))
}
