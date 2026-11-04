//go:build windows || darwin || linux

package cef

// pin_exports.go -- the shell and control-page origin pins. Native code cancels
// a navigation of either Gormlin-owned browser away from its own document and
// reports it here; the control page is dropped when it answers from the wrong
// document.

/*
#include "shim.h"
#include "shim_ext_go.h"
*/
import "C"

import (
	"context"
	"net/url"
	"time"
)

// pinRedactURL keeps scheme, host and path; userinfo, query and fragment never
// reach a log.
func pinRedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<invalid-url>"
	}
	if u.Opaque != "" {
		return u.Scheme + ":<opaque-redacted>"
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	out := u.String()
	if len(out) > 256 {
		out = out[:256]
	}
	return out
}

//export goCefNavigationRefused
func goCefNavigationRefused(handle C.int, kind C.int, raw *C.ushort, rawLen C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	target := pinRedactURL(decodeUTF16(raw, rawLen))
	if kind == 1 {
		h.log.Info("shell.navigation.refused", "module", moduleBrowser, "receipt", true,
			"handle", int(handle), "url", target, "pinned_to", "gormlin://shell/")
		return
	}
	h.log.Info("cef.extensions.control.navigation_refused", "module", moduleBrowser, "receipt", true,
		"handle", int(handle), "url", target, "pinned_to", extPageURL)
}

//export goCefExtMismatch
func goCefExtMismatch(handle C.int, where C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	h.log.Info("cef.extensions.control.page_mismatch", "module", moduleBrowser, "receipt", true,
		"handle", int(handle), "where", int(where), "expected", extPageURL)
	h.extDrop(Handle(handle), "control_page_navigated_away")
}

// extUnbind clears the native control binding (and any armed folder).
func (h *Host) extUnbind(handle Handle) {
	if err := h.Do(func() error { C.shim_ext_unbind(C.int(handle)); return nil }); err != nil {
		h.log.Warn("cef.extensions.control.unbind_failed", "effect", "native_binding_left_set", "module", moduleBrowser,
			"handle", int(handle), "error", err)
	}
}

// extDrop forgets the control browser, unbinds and closes it; the next
// operation makes a new one.
func (h *Host) extDrop(handle Handle, cause string) {
	x := extControl
	x.mu.Lock()
	if x.handle == handle {
		x.handle = 0
	}
	delete(x.loaded, handle)
	x.mu.Unlock()
	h.log.Warn("cef.extensions.control.dropped", "effect", "extension_control_page_closed", "module", moduleBrowser,
		"handle", handle, "cause", cause)
	go func() {
		h.extUnbind(handle)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.Close(ctx, handle); err != nil {
			h.log.Warn("cef.extensions.control.close_failed", "effect", "control_page_left_open", "module", moduleBrowser,
				"handle", handle, "error", err)
		}
	}()
}
