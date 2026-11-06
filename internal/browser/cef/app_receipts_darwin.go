//go:build darwin

package cef

/*
#include <stdlib.h>
*/
import "C"

import "strings"

// goCefMacAppReceipt reports application-level AppKit state that the Dock
// shows: launch completion, attention requests (bounces) and activation
// (shim_mac_attention_darwin.m). A "warn:" detail is a WARN, a "debug:"
// detail a DEBUG line (--debug=browser); everything else is an INFO receipt.
//
//export goCefMacAppReceipt
func goCefMacAppReceipt(action, detail *C.char) {
	log := macPageLog()
	text := C.GoString(detail)
	message := "cef.mac.app." + C.GoString(action)
	switch {
	case strings.HasPrefix(text, "warn:"):
		log.Warn(message, "module", moduleBrowser, "receipt", true, "detail", text)
	case strings.HasPrefix(text, "debug:"):
		log.Debug(message, "module", moduleBrowser,
			"detail", strings.TrimSpace(strings.TrimPrefix(text, "debug:")))
	default:
		log.Info(message, "module", moduleBrowser, "receipt", true, "detail", text)
	}
}
