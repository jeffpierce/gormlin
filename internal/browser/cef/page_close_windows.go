//go:build windows

package cef

import "C"

import (
	"log/slog"
	"sync/atomic"
)

// Receipts from shim_page_close_windows.c: a page tab asked to close, CEF's
// notice that it agreed (its window taken off the shell and destroyed), and a
// quit holding the shell's close while page tabs live.

// windowsQuitPending is set while the shell's close waits on the page tabs.
// WindowClosePending reports it, so the browser keeps the tab session through
// the closes the quit asked for and the person can still see and answer a
// page that asks.
var windowsQuitPending atomic.Bool

var quitResumeDispositions = map[int]string{0: "shell_close_requested", 1: "quit_cancelled_meanwhile",
	2: "page_tab_opened_meanwhile_asked_too", 3: "shell_window_unavailable"}

//export goCefPageCloseObservation
func goCefPageCloseObservation(event, handle, detail C.int, win32Error C.uint) {
	hd, d := int(handle), int(detail)
	// The quit state follows the shell even without a host to log to. An accepted
	// quit (7) leaves it set: the window is closing, and the session must not
	// lose a tab whose BeforeClose the fan-out has not reached yet.
	switch int(event) {
	case 6:
		windowsQuitPending.Store(true)
	case 8, 11:
		windowsQuitPending.Store(false)
	}
	if int(event) == 8 || int(event) == 11 {
		signalWindowCloseCancelled()
	}
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.close.page_observation.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown",
			"module", moduleBrowser, "handle", hd, "event", int(event))
		return
	}
	log := h.log
	switch int(event) {
	case 1:
		log.Info("cef.close.page_asked", "module", moduleBrowser, "receipt", true, "handle", hd, "for_quit", d != 0)
	case 2:
		log.Info("cef.close.page_ask_no_browser", "module", moduleBrowser, "receipt", true, "handle", hd, "cause", "browser_already_gone")
	case 3: // the shell's WM_CLOSE was CEF's notice that this page agreed to close
		if d == 1 {
			log.Info("cef.close.page_ready", "module", moduleBrowser, "receipt", true, "handle", hd,
				"close_notice", "absorbed_at_shell", "window", "moved_off_shell")
			return
		}
		log.Warn("cef.close.page_ready", "module", moduleBrowser, "receipt", true, "handle", hd,
			"close_notice", "absorbed_at_shell", "window", "still_in_shell", "win32_error", uint32(win32Error),
			"effect", "its_teardown_close_notice_reaches_the_shell_which_absorbs_it")
	case 4:
		log.Error("cef.close.page_window_destroy_not_posted", "module", moduleBrowser, "receipt", true, "handle", hd,
			"win32_error", uint32(win32Error), "effect", "tab_close_does_not_finish")
	case 5:
		log.Info("cef.close.page_window_destroyed", "module", moduleBrowser, "receipt", true, "handle", hd,
			"destroyed", true, "cause", "exact_window_token_retired_by_wm_ncdestroy")
	case 15:
		log.Error("cef.close.page_window_destroy_pending", "module", moduleBrowser, "receipt", true, "handle", hd,
			"win32_error", uint32(win32Error), "detail", d, "outcome", "native_destroy_pending", "effect", "tab_close_still_pending_retained_destroy_owner")
	case 6:
		log.Info("cef.quit.waits_on_pages", "module", moduleBrowser, "receipt", true, "page_tabs", d,
			"next", "each_page_is_asked_and_may_ask_the_person")
	case 7:
		log.Info("cef.quit.accepted", "module", moduleBrowser, "receipt", true, "waited_on_pages", d == 1,
			"host_shutdown_close", d == 2)
	case 8:
		log.Info("cef.quit.cancelled", "module", moduleBrowser, "receipt", true, "handle", hd, "page_tabs_left", d,
			"cause", "person_chose_stay", "effect", "window_stays_open")
	case 9:
		log.Info("cef.quit.page_asks", "module", moduleBrowser, "receipt", true, "handle", hd, "next", "person_answers_leave_or_stay")
	case 10:
		log.Info("cef.quit.resume_posted", "module", moduleBrowser, "receipt", true)
	case 11:
		log.Error("cef.quit.resume_not_posted", "module", moduleBrowser, "receipt", true, "win32_error", uint32(win32Error),
			"effect", "quit_ended_window_stays_open")
	case 12:
		log.Info("cef.quit.resumed", "module", moduleBrowser, "receipt", true, "disposition", quitResumeDispositions[d])
	case 14: // BeforeClose came before the page's readiness was seen
		log.Info("cef.close.page_closed_before_ready_seen", "module", moduleBrowser, "receipt", true, "handle", hd,
			"window", map[bool]string{true: "moved_off_shell", false: "still_in_shell_or_gone"}[d == 1],
			"win32_error", uint32(win32Error), "next", "window_destroyed_if_still_present")
	case 13: // handle 0: the readiness timer could not start; otherwise the watch table was full
		log.Warn("cef.close.page_watch_unavailable", "module", moduleBrowser, "receipt", true, "handle", hd,
			"watch_limit", d, "win32_error", uint32(win32Error),
			"effect", "a_page_that_agrees_closes_only_when_the_shell_gets_its_close_notice")
	default:
		log.Warn("cef.close.page_observation", "module", moduleBrowser, "handle", hd, "event", rawCode("page_close_event", int(event)),
			"effect", "unrecognized_native_receipt")
	}
}
