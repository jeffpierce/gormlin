//go:build darwin

package cef

/*
#include "shim.h"
int shim_mac_page_windows_live(void);
int shim_mac_page_live_handles(int* out, int cap);
*/
import "C"

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// goCefMacPageReceipt reports every page-window decision (create, bind,
// attach, detach, close, destroy). The detail begins with "warn:" when the
// decision is a fallback that needs attention; everything else is INFO.
//
//export goCefMacPageReceipt
func goCefMacPageReceipt(action *C.char, handle, browserID C.int, windowID C.long, x, y, w, h C.int, detail *C.char) {
	log := slog.Default()
	if host := getActiveHost(); host != nil && host.log != nil {
		log = host.log
	}
	text := C.GoString(detail)
	args := []any{"module", moduleBrowser, "receipt", true, "handle", int(handle),
		"browser_id", int(browserID), "window_id", int(windowID),
		"stage_rect", fmt.Sprintf("%d,%d %dx%d", int(x), int(y), int(w), int(h)),
		"detail", text}
	message := "cef.mac.page_window." + C.GoString(action)
	if strings.HasPrefix(text, "warn:") {
		log.Warn(message, args...)
		return
	}
	log.Info(message, args...)
}

// waitPageWindowsDestroyed blocks CEF shutdown until every page window has
// reported on_window_destroyed, as cefclient requires. It pumps through Do.
func (h *Host) waitPageWindowsDestroyed(ctx context.Context) error {
	started := time.Now()
	deadline := started.Add(10 * time.Second)
	for {
		var live int
		if err := h.Do(func() error { live = int(C.shim_mac_page_windows_live()); return nil }); err != nil {
			return err
		}
		if live == 0 {
			h.log.Info("cef.shutdown.page_windows_destroyed", "module", moduleBrowser,
				"receipt", true, "elapsed_ms", time.Since(started).Milliseconds())
			return nil
		}
		if time.Now().After(deadline) {
			var raw [64]C.int
			var handles []int
			_ = h.Do(func() error {
				n := int(C.shim_mac_page_live_handles(&raw[0], C.int(len(raw))))
				for i := 0; i < n; i++ {
					handles = append(handles, int(raw[i]))
				}
				return nil
			})
			h.log.Warn("cef.shutdown.page_windows_pending", "module", moduleBrowser,
				"receipt", true, "live_windows", live, "handles", handles,
				"cause", "on_window_destroyed_not_received_after_accepted_close",
				"effect", "windows_left_alone_native_shutdown_not_started")
			return fmt.Errorf("cef: %d page windows still alive before CEF shutdown", live)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}
