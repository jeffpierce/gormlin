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
		slog.Warn("cef.content.close_detach.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "handle", int(handle))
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

var (
	closeTargets = map[int]string{1: "detach_sink", 2: "shell_window"}
	closeOrigins = map[int]string{0: "none", 2: "page_before_close", 3: "live_page_teardown", 4: "agreed_page_left_shell"}
)

// goCefContentCloseExpectation reports one step of a page teardown's WM_CLOSE:
// a shell expectation consumed or retired by its fence, a bare shell close
// with none, or a detached page's close absorbed at the sink.
//
//export goCefContentCloseExpectation
func goCefContentCloseExpectation(event, target, handle C.int, seq C.uint, origin C.int, win32Error C.uint) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.content.close_expectation.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "handle", int(handle))
		return
	}
	if event == 8 { // the sink only ever hosts detached pages
		h.log.Info("cef.content.detached_close_absorbed", "module", moduleBrowser, "receipt", true,
			"target", closeTargets[int(target)], "cause", "detached_page_teardown_wm_close")
		return
	}
	args := []any{"module", moduleBrowser, "receipt", true, "target", closeTargets[int(target)],
		"handle", int(handle), "teardown_seq", uint32(seq), "teardown_origin", closeOrigins[int(origin)]}
	switch event {
	case 1:
		h.log.Info("cef.content.stray_close_absorbed", args...)
	case 2:
		h.log.Info("cef.content.close_expectation_retired", append(args, "cause", "teardown_posted_no_wm_close")...)
	case 3:
		h.log.Info("cef.content.shell_close_passed", append(args, "cause", "no_pending_page_teardown",
			"effect", "normal_close_handling")...)
	case 5:
		h.log.Warn("cef.content.close_expectation_refused", append(args, "cause", "expectation_table_full",
			"effect", "a wm_close from this teardown would reach normal close handling")...)
	case 6:
		h.log.Warn("cef.content.close_fence_failed", append(args, "win32_error", uint32(win32Error),
			"effect", "expectation_dropped")...)
	case 7:
		h.log.Info("cef.content.close_expectation_retired", append(args, "cause", "target_window_gone")...)
	default:
		h.log.Warn("cef.content.close_expectation", append(args, "event", rawCode("close_event", int(event)))...)
	}
}
