//go:build windows || darwin || linux

package cef

/*
#include "shim_extension_window.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var errExtensionWindowMissingTab = errors.New("extension tab open returned no tab ID")

// ExtensionWindowOpenError retains the replacement failure and the number of
// activation attempts started by the time the open settled.
type ExtensionWindowOpenError struct {
	Cause                error
	PresentationAttempts int
}

func (e *ExtensionWindowOpenError) Error() string { return e.Cause.Error() }
func (e *ExtensionWindowOpenError) Unwrap() error { return e.Cause }

func (h *Host) SetPrivateExtensionWindowOutcome(notify func(failed bool)) {
	h.life.extensionOutcome.Store(&notify)
}

func (h *Host) postPrivateExtensionWindowOutcome(failed bool) {
	if notify := h.life.extensionOutcome.Load(); notify != nil && *notify != nil {
		(*notify)(failed)
	}
}

func (h *Host) finishExtensionWindowFallback(key BrowserKey, private bool) (string, error) {
	status := C.int(C.SHIM_EXTENSION_WAIT)
	// Keep close admission alive across a busy UI queue. Only the observation
	// of an accepted close has a deadline.
	err := h.extensionWindowDispatch(context.Background(), func() {
		status = C.shim_extension_window_finish(C.uint64_t(key.token), nil, 0)
	})
	if private {
		if status == C.SHIM_EXTENSION_SOURCE_CLOSED {
			return "native_browser_already_closed", nil
		}
		if err != nil {
			return "native_browser_close_unconfirmed", err
		}
		if status != C.SHIM_EXTENSION_READY {
			return "native_browser_close_unconfirmed", fmt.Errorf("native private close refused: status %d", int(status))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		tick := time.NewTicker(extensionWindowPoll)
		defer tick.Stop()
		for !h.BrowserClosed(key) {
			select {
			case <-ctx.Done():
				return "native_browser_close_unconfirmed", ctx.Err()
			case <-tick.C:
			}
		}
		return "native_browser_closed", nil
	}

	switch {
	case status == C.SHIM_EXTENSION_SOURCE_CLOSED:
		return "native_browser_already_closed", nil
	case status == C.SHIM_EXTENSION_UNTOUCHED:
		return "native_window_untouched", nil
	case err != nil:
		return "native_window_visibility_unconfirmed", err
	case status != C.SHIM_EXTENSION_READY:
		return "native_window_visibility_unconfirmed", fmt.Errorf("native window visibility restore failed: status %d", int(status))
	default:
		return "native_window_visible", nil
	}
}

func (h *Host) extensionWindowFallback(id int, host, cause, tabID, effect, profile, settleOutcome string, settleMS int64, err, cleanupErr error) {
	attempts := 0
	var openErr *ExtensionWindowOpenError
	if errors.As(err, &openErr) {
		attempts = openErr.PresentationAttempts
	}
	var nativeCause error
	var dispatchErr *DispatchError
	if errors.As(err, &dispatchErr) {
		nativeCause = dispatchErr.Cause
	}
	h.log.Warn("browser extension window fallback", "module", moduleBrowser, "receipt", true,
		"source_browser_id", id, "url_host", host, "new_tab_id", tabID, "cause", cause, "effect", effect,
		"profile", profile, "settle_ms", settleMS, "settle_outcome", settleOutcome,
		"error", err, "native_cause", nativeCause, "presentation_attempts", attempts, "cleanup_error", cleanupErr)
}
