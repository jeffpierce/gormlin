//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrCloseTargetGone is RequestClose's answer when no browser answers to the
// handle any more: it has already closed.
var ErrCloseTargetGone = errors.New("cef: no browser to close: it has already closed")

// RequestClose asks the page in handle to close, as Chrome does when a person
// closes a tab, and returns without waiting for it. The page's beforeunload
// may ask the person (Leave this page?), who may Stay, so the close may never
// happen; nothing here waits for that answer. ack is closed when the browser
// reports BeforeClose; forget stops waiting for it and must be called when the
// close will not happen. Shutdown and cleanup use Close, which does not ask.
func (h *Host) RequestClose(ctx context.Context, handle Handle) (ack <-chan struct{}, forget func(), err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	wait := make(chan struct{})
	if !h.registerCloseWaiter(handle, wait) {
		close(wait) // BeforeClose already arrived
		return wait, func() {}, nil
	}
	forget = func() { h.removeCloseWaiter(handle, wait) }
	started := time.Now()
	asked := C.int(0)
	if err := h.DoContext(ctx, func() error {
		asked = C.shim_close_ask(C.int(handle))
		return nil
	}); err != nil {
		forget()
		h.log.Warn("cef.close.ask_failed", "module", moduleBrowser, "receipt", true, "handle", handle,
			"error", err, "effect", "page_not_asked_tab_stays_open")
		return nil, nil, err
	}
	switch {
	case asked == 0:
		forget()
		h.log.Info("cef.close.ask_target_gone", "module", moduleBrowser, "receipt", true, "handle", handle,
			"cause", "no_browser_for_handle")
		return nil, nil, ErrCloseTargetGone
	case asked < 0:
		forget()
		h.log.Warn("cef.close.ask_refused", "module", moduleBrowser, "receipt", true, "handle", handle,
			"cause", "page_window_could_not_leave_the_shell", "effect", "tab_stays_open")
		return nil, nil, fmt.Errorf("cef: close refused for handle=%d: its window could not be moved off the shell window", handle)
	}
	h.log.Info("cef.close.asked", "module", moduleBrowser, "receipt", true, "handle", handle,
		"dispatch_ms", time.Since(started).Milliseconds(), "next", "page_may_ask_then_before_close")
	return wait, forget, nil
}

// HandleClosed reports whether handle's browser has reported BeforeClose.
func (h *Host) HandleClosed(handle Handle) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, closed := h.closedAcks[handle]
	return closed
}

// windowCloseCancelled carries the end of a quit that waited on the pages
// without closing the window: the person chose Stay on a page's prompt, or
// nothing could resume the shell's close. Coalesced: one pending receive.
var windowCloseCancelled = make(chan struct{}, 1)

// WindowCloseCancelled receives when a quit that asked the pages ends with the
// window still open (Windows and Linux; a Mac quit belongs to AppKit). Pages
// that agreed before that have already closed, while the tab session was kept
// for the quit (WindowClosePending); the caller reconciles them now.
func (h *Host) WindowCloseCancelled() <-chan struct{} { return windowCloseCancelled }

func signalWindowCloseCancelled() {
	select {
	case windowCloseCancelled <- struct{}{}:
	default: // one is already waiting to be read; it covers this one
	}
}
