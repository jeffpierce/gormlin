//go:build windows || darwin

package cef

import "C"

import (
	"fmt"
	"log/slog"
)

var canvasPhases = map[int]string{1: "browser_created", 2: "main_frame_load_start"}

// goCefPageCanvas is the receipt for painting a Chrome-style page's BrowserView
// white (shim_page_canvas_windows.c); before is the color it replaced.
//
//export goCefPageCanvas
func goCefPageCanvas(handle, browserID, phase, outcome C.int, before, themePrimary C.uint) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.page_canvas.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "handle", int(handle))
		return
	}
	args := []any{"module", moduleBrowser, "receipt", true, "handle", int(handle),
		"browser_id", int(browserID), "phase", canvasPhases[int(phase)]}
	switch outcome {
	case 1:
		h.log.Info("cef.page_canvas.applied", append(args, "replaced_argb", argbHex(before),
			"theme_primary_background_argb", argbHex(themePrimary), "applied_argb", argbHex(0xFFFFFFFF))...)
	case 2:
		h.log.Debug("cef.page_canvas.kept", append(args, "argb", argbHex(before))...)
	case 3:
		h.log.Warn("cef.page_canvas.unavailable", append(args, "cause", "browser_view_not_found",
			"effect", "page_without_background_shows_theme_color")...)
	default:
		h.log.Warn("cef.page_canvas", append(args, "outcome", rawCode("canvas_outcome", int(outcome)))...)
	}
}

func argbHex(c C.uint) string { return fmt.Sprintf("#%08x", uint32(c)) }
