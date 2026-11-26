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

// ExtensionWindowOpen opens and presents a tab in the selected profile.
// An empty address requests that profile's Home.
type ExtensionWindowOpen func(ctx context.Context, address string, private bool) (tabID string, err error)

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
func goCefExtensionWindowSkipped(id, status C.int) {
	if h := getActiveHost(); h != nil {
		h.extensionWindowFallback(int(id), "", extensionWindowCause(status), "", "native_window_untouched", "", "", 0)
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
		h.extensionWindowFallback(int(id), "", "shell_unavailable", "", "native_window_untouched", profile, "", 0)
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
		settleMS = time.Since(blankSince).Milliseconds()
		settleOutcome = "interrupted"
	}

	var tabID, cause string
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
		var err error
		tabID, err = open(ctx, destination, private)
		switch {
		case ctx.Err() != nil:
			cause = "tab_open_timeout"
		case errors.Is(err, ErrExtensionShellUnavailable):
			cause = "shell_unavailable"
		case errors.Is(err, ErrExtensionTabNotShown):
			cause = "tab_not_shown"
		case errors.Is(err, ErrPrivateContextUnavailable):
			cause = "private_context_unavailable"
		case err != nil || tabID == "":
			cause = "tab_open_failed"
		}
	}

	if cause == "" {
		shownMS := time.Since(created).Milliseconds()
		status = C.SHIM_EXTENSION_WAIT
		err := h.extensionWindowDispatch(ctx, func() {
			if ctx.Err() == nil {
				status = C.shim_extension_window_finish(C.uint64_t(key.token), u16ptr(address), length)
			}
		})
		if err == nil && status == C.SHIM_EXTENSION_READY {
			for !h.BrowserClosed(key) && ctx.Err() == nil {
				select {
				case <-ctx.Done():
				case <-tick.C:
				}
			}
			if h.BrowserClosed(key) {
				h.log.Info("browser extension window adopted", "module", moduleBrowser, "receipt", true,
					"source_browser_id", id, "url_host", host, "new_tab_id", tabID,
					"profile", profile, "settle_ms", settleMS, "settle_outcome", settleOutcome,
					"creation_to_hide_ms", int(hideMS), "creation_to_tab_shown_ms", shownMS,
					"effect", "gormlin_tab_shown_native_browser_closed")
				return
			}
			cause = "native_close_timeout"
		} else if err != nil {
			cause = "native_close_dispatch_failed"
		} else {
			cause = extensionWindowCause(status)
		}
	}

	effect := "native_window_visible"
	status = C.SHIM_EXTENSION_WAIT
	err := h.extensionWindowDispatch(context.Background(), func() {
		status = C.shim_extension_window_finish(C.uint64_t(key.token), nil, 0)
	})
	switch {
	case status == C.SHIM_EXTENSION_SOURCE_CLOSED:
		effect = "native_browser_already_closed"
	case status == C.SHIM_EXTENSION_UNTOUCHED:
		effect = "native_window_untouched"
	case err != nil || status != C.SHIM_EXTENSION_READY:
		effect = "native_window_visibility_unconfirmed"
	}
	h.extensionWindowFallback(id, host, cause, tabID, effect, profile, settleOutcome, settleMS)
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

func (h *Host) extensionWindowFallback(id int, host, cause, tabID, effect, profile, settleOutcome string, settleMS int64) {
	h.log.Warn("browser extension window fallback", "module", moduleBrowser, "receipt", true,
		"source_browser_id", id, "url_host", host, "new_tab_id", tabID, "cause", cause, "effect", effect,
		"profile", profile, "settle_ms", settleMS, "settle_outcome", settleOutcome)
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
