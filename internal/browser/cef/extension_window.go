//go:build windows || darwin || linux

package cef

/*
#include "shim_extension_window.h"
*/
import "C"

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
)

const extensionWindowTimeout = 12 * time.Second
const extensionWindowPoll = 40 * time.Millisecond
const extensionWindowSettle = time.Second

// ExtensionWindowOpen opens a tab in the requested profile. An empty address
// requests that profile's Home.
type ExtensionWindowOpen func(ctx context.Context, address string, private bool) (ExtensionWindowReplacement, error)

var (
	ErrExtensionShellUnavailable = errors.New("shell_unavailable")
	ErrExtensionTabNotShown      = errors.New("tab_not_shown")
)

func (h *Host) SetExtensionWindowOpen(open ExtensionWindowOpen) {
	h.life.extensionWindow.Store(&open)
}

//export goCefExtensionDefaultClientClosing
func goCefExtensionDefaultClientClosing() {
	if h := getActiveHost(); h != nil && h.life.extensionClosing.CompareAndSwap(false, true) {
		h.log.Warn("browser extension default client requested during shutdown", "module", moduleBrowser,
			"receipt", true, "cause", "host_closing", "effect", "native_browser_remains_managed")
	}
}

//export goCefExtensionWindowSkipped
func goCefExtensionWindowSkipped(id, status, privateTab, closeRequested C.int) {
	if h := getActiveHost(); h != nil {
		profile, effect := "", "native_window_untouched"
		if status == C.SHIM_EXTENSION_SHELL_UNAVAILABLE {
			profile = "normal"
		}
		if privateTab != 0 {
			profile, effect = "private", "native_browser_close_requested"
			if closeRequested == 0 {
				effect = "native_browser_close_unconfirmed"
			}
		}
		h.extensionWindowFallback(int(id), "", extensionWindowCause(status), "", effect, profile, "", 0, nil, nil)
		if privateTab != 0 {
			// Posting shell state can dispatch back to the CEF UI thread.
			go h.postPrivateExtensionWindowOutcome(true)
		}
	}
}

//export goCefExtensionPrivateWindowHidden
func goCefExtensionPrivateWindowHidden(id, elapsedMS C.int) {
	if h := getActiveHost(); h != nil {
		h.log.Info("browser extension private window hidden", "module", moduleBrowser, "receipt", true,
			"source_browser_id", int(id), "creation_to_hide_ms", int(elapsedMS))
	}
}

//export goCefExtensionWindowCreated
func goCefExtensionWindowCreated(token C.ulonglong, id, privateTab C.int) C.int {
	h := getActiveHost()
	if h == nil {
		return 0
	}
	private := privateTab != 0
	profile := "normal"
	if private {
		profile = "private"
	}
	open := h.life.extensionWindow.Load()
	if open == nil || *open == nil {
		return 0
	}
	key := BrowserKey{epoch: h.life.epoch, token: uint64(token)}
	go h.adoptExtensionWindow(key, int(id), time.Now(), *open, private, profile)
	return 1
}

func (h *Host) adoptExtensionWindow(key BrowserKey, id int, created time.Time, open ExtensionWindowOpen, private bool, profile string) {
	ctx, cancel := context.WithDeadline(context.Background(), created.Add(extensionWindowTimeout))
	defer cancel()
	tick := time.NewTicker(extensionWindowPoll)
	defer tick.Stop()

	address := make([]uint16, 32768)
	var length, hideMS C.int
	var rawAddress, destination, host, settleOutcome string
	var blankSince time.Time
	var settleMS int64
	var supported bool
	var probeErr error
	status := C.int(C.SHIM_EXTENSION_WAIT)
	for ctx.Err() == nil {
		probeErr = h.extensionWindowDispatch(ctx, func() {
			status = C.shim_extension_window_probe(C.uint64_t(key.token), u16ptr(address), C.int(len(address)), &length, &hideMS)
		})
		if probeErr != nil {
			break
		}
		if status == C.SHIM_EXTENSION_READY {
			rawAddress = decodeUTF16(u16ptr(address), length)
			destination, host, supported = extensionWindowDestination(rawAddress)
			if private {
				host = ""
			}
			if !supported || destination != "" {
				if !blankSince.IsZero() {
					settleMS = time.Since(blankSince).Milliseconds()
					settleOutcome = "navigated"
				}
				break
			}
			if blankSince.IsZero() {
				blankSince = time.Now()
			}
			if waited := time.Since(blankSince); waited >= extensionWindowSettle {
				settleMS = waited.Milliseconds()
				settleOutcome = "home"
				break
			}
		} else if status != C.SHIM_EXTENSION_WAIT && status != C.SHIM_EXTENSION_WINDOW_UNAVAILABLE {
			break
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	if !blankSince.IsZero() && settleOutcome == "" {
		settleMS, settleOutcome = time.Since(blankSince).Milliseconds(), "interrupted"
	}

	var replacement ExtensionWindowReplacement
	var cause string
	failureErr := probeErr
	if failureErr == nil {
		failureErr = ctx.Err()
	}
	switch {
	case ctx.Err() != nil && status == C.SHIM_EXTENSION_WINDOW_UNAVAILABLE:
		cause = "native_window_unavailable"
	case ctx.Err() != nil:
		cause = "initial_address_timeout"
	case errors.Is(probeErr, ErrHostClosed):
		cause = "host_closing"
	case probeErr != nil:
		cause = "native_window_dispatch_failed"
	case status != C.SHIM_EXTENSION_READY:
		cause = extensionWindowCause(status)
	default:
		if !supported || (private && strings.HasPrefix(strings.ToLower(rawAddress), "chrome-extension:")) {
			cause = "unsupported_native_address"
			break
		}
		replacement, failureErr = open(ctx, destination, private)
		if failureErr == nil && replacement.TabID == "" {
			failureErr = errExtensionWindowMissingTab
		}
		switch {
		case ctx.Err() != nil:
			cause = "tab_open_timeout"
			if failureErr == nil {
				failureErr = ctx.Err()
			}
		case errors.Is(failureErr, ErrExtensionShellUnavailable):
			cause = "shell_unavailable"
		case errors.Is(failureErr, ErrExtensionTabNotShown):
			cause = "tab_not_shown"
		case errors.Is(failureErr, ErrPrivateContextUnavailable):
			cause = "private_context_unavailable"
		case failureErr != nil:
			cause = "tab_open_failed"
		}
	}

	if cause == "" {
		var visibility C.shim_extension_visibility_t
		shownMS := time.Since(created).Milliseconds()
		status = C.SHIM_EXTENSION_WAIT
		err := h.extensionWindowDispatch(ctx, func() {
			if ctx.Err() == nil {
				status = C.shim_extension_window_finish(C.uint64_t(key.token), u16ptr(address), length, &visibility)
			}
		})
		if err == nil && status == C.SHIM_EXTENSION_READY {
			for !h.BrowserClosed(key) && ctx.Err() == nil {
				select {
				case <-ctx.Done():
				case <-tick.C:
				}
			}
		}
		if h.BrowserClosed(key) {
			effect, elapsedKey := extensionWindowAdoptedEffect(private, replacement.Unselected)
			h.log.Info("browser extension window adopted", "module", moduleBrowser, "receipt", true, "native_visibility_sample", "before_close_request",
				"source_browser_id", id, "url_host", host, "new_tab_id", replacement.TabID,
				"profile", profile, "settle_ms", settleMS, "settle_outcome", settleOutcome, "unselected", replacement.Unselected,
				"creation_to_hide_ms", int(hideMS), elapsedKey, shownMS, "effect", effect,
				"window_count", int(visibility.window_count), "visible_ms", int(visibility.visible_ms),
				"first_show_tick_ms", uint64(visibility.first_show_tick_ms), "native_visibility_observed", visibility.native_visibility_observed != 0,
				"blocked_show_count", int(visibility.blocked_show_count), "blocked_focus_count", int(visibility.blocked_focus_count))
			if private {
				h.postPrivateExtensionWindowOutcome(false)
			}
			return
		}
		switch {
		case err != nil:
			cause, failureErr = "native_close_dispatch_failed", err
		case status == C.SHIM_EXTENSION_READY:
			cause, failureErr = "native_close_timeout", ctx.Err()
		default:
			cause = extensionWindowCause(status)
		}
	}

	effect, cleanupErr := h.settleExtensionWindowFallback(key, private, replacement, cause, failureErr)
	h.extensionWindowFallback(id, host, cause, replacement.TabID, effect, profile, settleOutcome, settleMS, failureErr, cleanupErr)
	if private {
		h.postPrivateExtensionWindowOutcome(true)
	}
}

// These small CEF UI commands finish synchronously. Keep the calling Go
// buffers alive until the command has settled even as the adoption deadline expires.
func (h *Host) extensionWindowDispatch(ctx context.Context, fn func()) error {
	for ctx.Err() == nil {
		err := h.doDuringShutdown(context.Background(), func() error { fn(); return nil })
		if !errors.Is(err, ErrHostBusy) {
			return err
		}
		select {
		case <-h.Retired():
			return ErrHostClosed
		case <-ctx.Done():
		case <-time.After(extensionWindowPoll):
		}
	}
	return ctx.Err()
}

func extensionWindowCause(status C.int) string {
	switch status {
	case C.SHIM_EXTENSION_PROFILE_MISMATCH:
		return "profile_mismatch"
	case C.SHIM_EXTENSION_CONTEXT_UNAVAILABLE:
		return "private_context_unavailable"
	case C.SHIM_EXTENSION_WINDOW_UNAVAILABLE:
		return "native_window_unavailable"
	case C.SHIM_EXTENSION_SOURCE_CLOSED:
		return "source_already_closed"
	case C.SHIM_EXTENSION_ADDRESS_UNSUPPORTED:
		return "unsupported_native_address"
	case C.SHIM_EXTENSION_SOURCE_CHANGED:
		return "source_address_changed"
	case C.SHIM_EXTENSION_HOST_CLOSING:
		return "host_closing"
	case C.SHIM_EXTENSION_SHELL_UNAVAILABLE:
		return "shell_unavailable"
	case C.SHIM_EXTENSION_CLOSE_FAILED:
		return "native_close_refused"
	default:
		return "native_window_dispatch_failed"
	}
}

func extensionWindowDestination(address string) (target, hostname string, supported bool) {
	// Chromium's two new-tab surfaces and an explicit blank page all open
	// Gormlin's configured Home, just like pressing the New Tab button.
	normalized := strings.TrimSuffix(strings.ToLower(address), "/")
	switch normalized {
	case "about:blank", "chrome://newtab", "chrome://new-tab-page":
		return "", "", true
	}
	u, err := url.Parse(address)
	if err != nil {
		return "", "", false
	}
	switch u.Scheme {
	case "http", "https", "chrome-extension":
		return address, u.Hostname(), u.Hostname() != ""
	case "file":
		return address, u.Hostname(), true
	default:
		return "", "", false
	}
}
