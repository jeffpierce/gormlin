//go:build windows || darwin || linux

package cef

// app_link.go -- a page that sends a frame to another application's link
// (linear://, mailto:, zoommtg://) keeps its page. Chromium has no loader for
// such a scheme: left alone, the navigation fails with ERR_UNKNOWN_URL_SCHEME
// and, in the main frame, the error page replaces the site. Native code
// (shim_app_link.c) asks here at on_before_browse and cancels the navigation;
// the host receives EventAppLink and offers the registered application. The
// engine then reports ERR_ABORTED for the cancelled navigation, which
// IsAppLink lets a consumer tell from a failed load.

/*
#include "shim.h"
*/
import "C"

import "strings"

// EventAppLink is a cancelled navigation to another application's link.
// Go-only: never a SHIM_EV code. Handle is the owning tab (the opener tab for
// a page popup), or 0 when the browser has no tab.
const EventAppLink EventKind = 63

// AppLinkRequest is the link a page asked for. URL is the whole address: it
// can carry tokens, so it is handed to the operating system and never logged.
type AppLinkRequest struct {
	URL         string
	UserGesture bool
	MainFrame   bool
}

// documentSchemes are the schemes Chromium 156 loads as a document in a
// frame, plus Gormlin's own. Any other scheme belongs to another application.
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

// goCefAppLink runs on the CEF UI thread inside on_before_browse and answers
// from memory. 1 cancels the navigation; the committed page stays.
//
//export goCefAppLink
func goCefAppLink(owner C.int, browserID C.int, raw *C.ushort, rawLen C.int, userGesture C.int, mainFrame C.int) C.int {
	url := decodeUTF16(raw, rawLen)
	if !IsAppLink(url) {
		return 0
	}
	h := getActiveHost()
	if h == nil {
		return 1
	}
	h.log.Info("browser.app_link.page_kept", "module", moduleBrowser, "receipt", true,
		"handle", int(owner), "browser_id", int(browserID), "url", pinRedactURL(url),
		"user_gesture", userGesture != 0, "main_frame", mainFrame != 0,
		"decision", "navigation_cancelled", "cause", "scheme_is_not_a_document_scheme")
	h.dispatchEvent(Event{Handle: Handle(owner), Kind: EventAppLink,
		AppLink: AppLinkRequest{URL: url, UserGesture: userGesture != 0, MainFrame: mainFrame != 0}})
	return 1
}
