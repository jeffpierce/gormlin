//go:build windows || darwin || linux

package cef

import "C"

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"unsafe"
)

var canvasPhases = map[int]string{1: "browser_created", 2: "main_frame_commit", 3: "renderer_probe", 4: "load_end_fallback"}
var canvasKinds = map[int]string{1: "prepaint", 2: "blank", 3: "gormlin", 4: "web_pending", 5: "web_light", 6: "web_dark", 7: "unmanaged_chrome"}
var canvasOutcomes = map[int]string{1: "applied", 2: "kept", 3: "unavailable", 4: "probe_failed", 5: "probe_abandoned"}

//export goCefPageCanvas
func goCefPageCanvas(handle, browserID, phase, kind, outcome C.int, before, themePrimary, applied C.uint, cause *C.char) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.page_canvas.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "handle", int(handle))
		return
	}
	args := []any{"module", moduleBrowser, "receipt", true, "handle", int(handle),
		"browser_id", int(browserID), "phase", canvasPhases[int(phase)],
		"page_kind", canvasKinds[int(kind)], "outcome", canvasOutcomes[int(outcome)]}
	if cause != nil {
		args = append(args, "cause", C.GoString(cause))
	}
	switch outcome {
	case 1:
		h.log.Info("cef.page_canvas.applied", append(args, "replaced_argb", argbHex(before),
			"theme_primary_background_argb", argbHex(themePrimary), "applied_argb", argbHex(applied))...)
	case 2:
		h.log.Debug("cef.page_canvas.kept", append(args, "applied_argb", argbHex(applied))...)
	case 3:
		h.log.Warn("cef.page_canvas.unavailable", args...)
	case 4:
		h.log.Warn("cef.page_canvas.paint_probe_failed", args...)
	case 5:
		// Shim outcome 5 (PROBE_ABANDONED, shim_page_canvas.c): the page's close
		// was already asked when its renderer context went away, so the probe ended
		// with the page. That is the close working, not a probe failure; outcome 4
		// on a live page still warns.
		h.log.Debug("cef.page_canvas.probe_abandoned", args...)
	default:
		h.log.Warn("cef.page_canvas", append(args, "outcome_code", rawCode("canvas_outcome", int(outcome)))...)
	}
}

func argbHex(c C.uint) string { return fmt.Sprintf("#%08x", uint32(c)) }

//export goCefPageCanvasScheme
func goCefPageCanvasScheme(raw *C.char, size C.int) C.int {
	return C.int(decodePageCanvasScheme(C.GoBytes(unsafe.Pointer(raw), size)))
}

func decodePageCanvasScheme(payload []byte) int {
	if len(payload) == 1 && payload[0] >= '1' && payload[0] <= '4' {
		return int(payload[0] - '0')
	}
	// Keep accepting the old fixture shape while the native renderer route
	// supplies a compact decimal scheme code above.
	var response struct {
		Result struct {
			Type  string `json:"type"`
			Value int    `json:"value"`
		} `json:"result"`
		Exception json.RawMessage `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(payload, &response); err != nil || response.Exception != nil ||
		response.Result.Type != "number" || response.Result.Value < 1 || response.Result.Value > 4 {
		return 0
	}
	return response.Result.Value
}
