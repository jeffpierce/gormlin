//go:build windows || darwin || linux

package cef

// app_link.go -- a page that sends its tab to another application's link
// (linear://, mailto:, zoommtg://) keeps its page. Chromium has no loader for
// such a scheme: left alone, the navigation fails with ERR_UNKNOWN_URL_SCHEME
// and the error page replaces the site (witnessed 2026-11-13: linear.app sends
// every visit to linear://<workspace>/..., so the site could not be used).
// Native code asks here at on_before_browse and cancels the navigation; the
// engine then reports ERR_ABORTED for it, which IsAppLink lets a consumer
// tell from a failed load. Gormlin does not hand the link to the OS.

/*
#include "shim.h"
*/
import "C"

import "strings"

// documentSchemes are the schemes Chromium 156 loads as a document in a tab,
// plus Gormlin's own. Any other scheme belongs to another application.
var documentSchemes = map[string]bool{
	"http": true, "https": true, "file": true, "data": true, "about": true,
	"blob": true, "filesystem": true, "javascript": true, "view-source": true,
	"chrome": true, "chrome-extension": true, "chrome-untrusted": true,
	"chrome-search": true, "chrome-error": true, "devtools": true,
	"isolated-app": true, "gormlin": true,
}

// IsAppLink reports whether raw is an address whose scheme the engine does
// not load as a document.
func IsAppLink(raw string) bool {
	scheme, _, found := strings.Cut(raw, ":")
	return found && scheme != "" && !documentSchemes[strings.ToLower(scheme)]
}

// goCefAppLinkKept runs on the CEF UI thread inside on_before_browse and
// answers from memory. 1 cancels the navigation; the committed page stays.
//
//export goCefAppLinkKept
func goCefAppLinkKept(handle C.int, browserID C.int, raw *C.ushort, rawLen C.int, userGesture C.int) C.int {
	url := decodeUTF16(raw, rawLen)
	if !IsAppLink(url) {
		return 0
	}
	if h := getActiveHost(); h != nil {
		h.log.Info("browser.app_link.page_kept", "module", moduleBrowser, "receipt", true,
			"handle", int(handle), "browser_id", int(browserID), "url", pinRedactURL(url),
			"user_gesture", userGesture != 0, "decision", "navigation_cancelled",
			"cause", "scheme_is_not_a_document_scheme")
	}
	return 1
}
