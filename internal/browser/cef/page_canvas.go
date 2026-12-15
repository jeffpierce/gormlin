//go:build windows || darwin || linux

package cef

import "C"

import (
	"fmt"
	"log/slog"
	"unicode/utf16"
	"unsafe"
)

var canvasPhases = map[int]string{1: "browser_created", 2: "main_frame_commit", 3: "renderer_probe", 4: "load_end_fallback"}
var canvasKinds = map[int]string{1: "prepaint", 2: "blank", 3: "gormlin", 4: "web_pending", 5: "web_light", 6: "web_dark", 7: "unmanaged_chrome"}
var canvasOutcomes = map[int]string{1: "applied", 2: "kept", 3: "unavailable", 4: "probe_failed", 5: "probe_abandoned", 6: "probe_dispatched", 7: "probe_timeout"}

func pageCanvasOutcomeLog(outcome int) (string, slog.Level) {
	switch outcome {
	case 1:
		return "cef.page_canvas.applied", slog.LevelInfo
	case 2:
		return "cef.page_canvas.kept", slog.LevelDebug
	case 3:
		return "cef.page_canvas.unavailable", slog.LevelWarn
	case 4:
		return "cef.page_canvas.paint_probe_failed", slog.LevelWarn
	case 5:
		return "cef.page_canvas.probe_abandoned", slog.LevelDebug
	case 6:
		return "cef.page_canvas.probe_dispatched", slog.LevelInfo
	case 7:
		return "cef.page_canvas.probe_timeout", slog.LevelWarn
	default:
		return "cef.page_canvas", slog.LevelWarn
	}
}

func pageCanvasRendererCause(code int) string {
	causes := [...]string{
		"none", "renderer_context_unavailable", "renderer_handler_allocation_failed",
		"renderer_report_function_create_failed", "renderer_script_too_long",
		"renderer_script_evaluation_failed", "renderer_runner_function_create_failed",
		"renderer_report_function_missing", "renderer_invalid_scheme",
		"renderer_probe_exception", "renderer_probe_execution_failed",
		"renderer_probe_request_limit", "renderer_bad_probe_request",
	}
	if code < 0 || code >= len(causes) {
		return "renderer_unknown_cause"
	}
	return causes[code]
}

func pageCanvasMessage(units []uint16) string {
	if len(units) > 128 {
		units = units[:128]
	}
	return string(utf16.Decode(units))
}

func pageCanvasDetail(raw *C.ushort, size C.int) string {
	if raw == nil || size <= 0 {
		return ""
	}
	n := int(size)
	if n > 128 {
		n = 128
	}
	return pageCanvasMessage(unsafe.Slice((*uint16)(unsafe.Pointer(raw)), n))
}

//export goCefPageCanvas
func goCefPageCanvas(handle, browserID, phase, kind, outcome C.int,
	before, themePrimary, applied C.uint, cause *C.char,
	rendererCause C.int, detail *C.ushort, detailLen C.int) {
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
	if rendererCause != 0 {
		args = append(args, "renderer_cause", pageCanvasRendererCause(int(rendererCause)))
	}
	if detailText := pageCanvasDetail(detail, detailLen); detailText != "" {
		args = append(args, "renderer_exception", detailText)
	}
	if outcome == 1 {
		args = append(args, "replaced_argb", argbHex(before),
			"theme_primary_background_argb", argbHex(themePrimary), "applied_argb", argbHex(applied))
	} else if outcome == 2 {
		args = append(args, "applied_argb", argbHex(applied))
	} else if outcome < 1 || outcome > 7 {
		args = append(args, "outcome_code", rawCode("canvas_outcome", int(outcome)))
	}
	event, level := pageCanvasOutcomeLog(int(outcome))
	switch level {
	case slog.LevelDebug:
		h.log.Debug(event, args...)
	case slog.LevelInfo:
		h.log.Info(event, args...)
	default:
		h.log.Warn(event, args...)
	}
}

func argbHex(c C.uint) string { return fmt.Sprintf("#%08x", uint32(c)) }
