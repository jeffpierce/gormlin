//go:build windows

package cef

/*
#include "shim_browser_watch.h"
*/
import "C"

import (
	"context"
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

// browserWatchWarnMS mirrors WATCH_WARN_MS (shim_browser_watch.c:24): how long
// after close a browser may stay referenced before the tick settles it as
// outcome 3. A shutdown flush (outcome 4) before this is not a leak.
const browserWatchWarnMS = 10000

// browserWatchVerdict is the log decision for one watch outcome.
type browserWatchVerdict struct {
	msg, cause, effect string
	level              slog.Level
}

// watchVerdict decides level and cause for outcomes 2-6; ok is false for any
// other code. Pure, so it is testable without CEF. Outcome 4 is WARN only at or
// past the deadline (the tick should already have settled it); earlier, the
// shutdown flush simply caught a browser not yet released, so DEBUG.
func watchVerdict(outcome int, elapsedMS uint64) (v browserWatchVerdict, ok bool) {
	const closed = "cef.browser.closed_still_referenced"
	switch outcome {
	case 2:
		return browserWatchVerdict{"cef.browser.freed_after_close", "no_other_reference", "", slog.LevelDebug}, true
	case 3:
		return browserWatchVerdict{closed, "reference_never_released", "closed_browser_memory_kept_until_exit", slog.LevelWarn}, true
	case 4:
		if elapsedMS < browserWatchWarnMS {
			return browserWatchVerdict{closed, "still_referenced_before_deadline", "released_at_shutdown", slog.LevelDebug}, true
		}
		return browserWatchVerdict{closed, "reference_never_released", "released_at_shutdown", slog.LevelWarn}, true
	case 5:
		return browserWatchVerdict{"cef.browser.freed_after_close", "no_other_reference_at_shutdown", "", slog.LevelDebug}, true
	case 6:
		return browserWatchVerdict{"cef.browser.watch_full", "watch_slots_full", "released_without_observing", slog.LevelDebug}, true
	}
	return browserWatchVerdict{}, false
}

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
	v, ok := watchVerdict(int(outcome), uint64(elapsedMS))
	if !ok {
		log.Warn("cef.browser.watch", append(args, "outcome", rawCode("browser_watch_outcome", int(outcome)))...)
		return
	}
	args = append(args, "cause", v.cause)
	if v.effect != "" {
		args = append(args, "effect", v.effect)
	}
	log.Log(context.Background(), v.level, v.msg, args...)
}