//go:build windows

package cef

/*
#include "shim_browser_watch.h"
*/
import "C"

import (
	"log/slog"
	"time"
)

// browserWatchEvery is how often the host loop asks the closed-browser watch
// (shim_browser_watch.c) whether each closed tab's browser is free yet. The
// watch holds the slot's own reference until then, so this bounds how much
// later than CEF's last release the browser is freed.
const browserWatchEvery = 250 * time.Millisecond

// tickBrowserWatch runs on the host thread.
func tickBrowserWatch() { C.shim_browser_watch_tick() }

// goCefBrowserWatch reports the end of one closed browser's watch: freed
// (nothing but the watch held it), or still referenced after the deadline or
// at shutdown, which means some code kept a reference CEF handed it
// (gormlin_bugs:591). freed/stillReferenced count every closed browser since
// the host started.
//
//export goCefBrowserWatch
func goCefBrowserWatch(handle, browserID, outcome C.int, elapsedMS, freed, stillReferenced C.ulonglong) {
	log := slog.Default()
	if h := getActiveHost(); h != nil {
		log = h.log
	}
	args := []any{"module", moduleBrowser, "handle", int(handle), "browser_id", int(browserID),
		"after_close_ms", uint64(elapsedMS), "closed_browsers_freed", uint64(freed),
		"closed_browsers_still_referenced", uint64(stillReferenced)}
	switch outcome {
	case 2:
		log.Debug("cef.browser.freed_after_close", append(args, "cause", "no_other_reference")...)
	case 3:
		log.Warn("cef.browser.closed_still_referenced", append(args, "cause", "reference_never_released",
			"effect", "closed_browser_memory_kept_until_exit")...)
	case 4:
		log.Warn("cef.browser.closed_still_referenced", append(args, "cause", "reference_never_released",
			"effect", "released_at_shutdown")...)
	case 5:
		log.Debug("cef.browser.freed_after_close", append(args, "cause", "no_other_reference_at_shutdown")...)
	case 6:
		log.Debug("cef.browser.watch_full", append(args, "cause", "watch_slots_full",
			"effect", "released_without_observing")...)
	default:
		log.Warn("cef.browser.watch", append(args, "outcome", rawCode("browser_watch_outcome", int(outcome)))...)
	}
}
