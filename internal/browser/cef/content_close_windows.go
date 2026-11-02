//go:build windows

package cef

import "C"

import "log/slog"

// Receipts from shim_content_close_windows.c: a page browser's own close
// posts WM_CLOSE to its root window, which must never be the shell.

var contentDetachOutcomes = map[int]string{1: "detached", 2: "no_window", -1: "sink_unavailable", -2: "reparent_failed"}

//export goCefContentCloseDetached
func goCefContentCloseDetached(handle C.int, outcome C.int, win32Error C.uint) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.content.close_detach.no_active_host", "module", moduleBrowser, "handle", int(handle))
		return
	}
	name := contentDetachOutcomes[int(outcome)]
	if outcome < 0 {
		h.log.Warn("cef.content.close_detach", "module", moduleBrowser, "receipt", true, "handle", int(handle),
			"outcome", name, "win32_error", uint32(win32Error), "effect", "close_refused")
		return
	}
	h.log.Info("cef.content.close_detach", "module", moduleBrowser, "receipt", true, "handle", int(handle),
		"outcome", name)
}

//export goCefContentStrayCloseAbsorbed
func goCefContentStrayCloseAbsorbed(target C.int, handle C.int, ageMs C.longlong) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.content.stray_close.no_active_host", "module", moduleBrowser, "handle", int(handle))
		return
	}
	where, cause := "detach_sink", "detached_page_closed"
	switch target {
	case 2:
		where, cause = "shell_window", "page_window_gone"
	case 3:
		where, cause = "shell_window", "recent_page_teardown"
	}
	h.log.Info("cef.content.stray_close_absorbed", "module", moduleBrowser, "receipt", true,
		"target", where, "cause", cause, "handle", int(handle), "teardown_age_ms", int64(ageMs))
}
