//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"sync"
	"time"
)

// pageStalledSince is when the engine reported each browser's renderer
// unresponsive, keyed by native browser id, until it answers again.
var pageStalledSince sync.Map

// goCefPageResponsive records the engine's report that a page's renderer
// stopped answering (responsive 0) or answers again (1). While it is stalled
// the page shows no caret and applies typed keys only when it recovers.
//
//export goCefPageResponsive
func goCefPageResponsive(owner C.int, browserID C.int, responsive C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	id := int(browserID)
	if responsive == 0 {
		pageStalledSince.Store(id, time.Now())
		h.log.Warn("browser.page.unresponsive", "module", moduleBrowser, "receipt", true,
			"handle", int(owner), "browser_id", id, "cause", "renderer_stopped_answering_the_browser",
			"effect", "page_shows_no_caret_and_applies_input_late")
		return
	}
	stalledMS := int64(-1)
	if since, ok := pageStalledSince.LoadAndDelete(id); ok {
		stalledMS = time.Since(since.(time.Time)).Milliseconds()
	}
	h.log.Info("browser.page.responsive_again", "module", moduleBrowser, "receipt", true,
		"handle", int(owner), "browser_id", id, "stalled_ms", stalledMS)
}
