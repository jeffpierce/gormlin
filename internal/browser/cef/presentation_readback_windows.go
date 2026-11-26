package cef

/*
#include "shim_presentation_trace.h"
*/
import "C"

import (
	"image"
	"log/slog"
	"slices"
	"unicode/utf16"
)

func nativeRect(rect C.RECT) *image.Rectangle {
	return &image.Rectangle{Min: image.Pt(int(rect.left), int(rect.top)), Max: image.Pt(int(rect.right), int(rect.bottom))}
}

func observedWindow(raw C.shim_presentation_window_t) observedPresentationWindow {
	window := observedPresentationWindow{HWND: uintptr(raw.hwnd), Visible: raw.visible != 0, Iconic: raw.iconic != 0}
	if raw.window_ok != 0 {
		window.Window = nativeRect(raw.window)
	}
	if raw.client_ok != 0 {
		window.Client = nativeRect(raw.client)
	}
	if raw.style_ok != 0 {
		window.Style = &presentationStyle{
			Visible: raw.style&C.WS_VISIBLE != 0, ClipSiblings: raw.style&C.WS_CLIPSIBLINGS != 0,
			ClipChildren: raw.style&C.WS_CLIPCHILDREN != 0,
		}
	}
	switch raw.region_type {
	case C.NULLREGION:
		window.RegionType, window.Region = "null", &image.Rectangle{}
	case C.SIMPLEREGION:
		window.RegionType, window.Region = "simple", nativeRect(raw.region)
	case C.COMPLEXREGION:
		window.RegionType, window.Region = "complex", nativeRect(raw.region)
	case C.ERROR:
		window.RegionType = "none"
		if raw.hwnd == 0 {
			window.RegionType = "unavailable"
		}
	default:
		window.RegionType = "unavailable"
	}
	return window
}

type presentationIdentity struct {
	HWND  uintptr `json:"hwnd"`
	Class string  `json:"class"`
}

func windowIdentity(raw C.shim_presentation_identity_t) presentationIdentity {
	var name []uint16
	for _, ch := range raw.class_name {
		if ch == 0 {
			break
		}
		name = append(name, uint16(ch))
	}
	return presentationIdentity{HWND: uintptr(raw.hwnd), Class: string(utf16.Decode(name))}
}

type presentationWin32Failure struct {
	Step  string  `json:"step"`
	HWND  uintptr `json:"hwnd"`
	Error uint32  `json:"win32_error"`
}

func win32Failures(raw C.shim_presentation_failures_t) []presentationWin32Failure {
	failures := make([]presentationWin32Failure, 0, int(raw.count))
	for _, entry := range raw.entries[:int(raw.count)] {
		failures = append(failures, presentationWin32Failure{Step: C.GoString(entry.step), HWND: uintptr(entry.hwnd), Error: uint32(entry.error)})
	}
	return failures
}

func logPresentationProbeFailure(log *slog.Logger, handle Handle, source string, previous *[]presentationWin32Failure, failures []presentationWin32Failure) {
	if len(failures) != 0 && !slices.Equal(*previous, failures) {
		log.Warn("browser presentation Win32 probe failed", "module", moduleBrowser, "receipt", true,
			"handle", handle, "source", source, "effect", "native_presentation_readback_incomplete", "win32_failures", failures)
	}
	*previous = failures
}

//export goCefPresentationWin32Failure
func goCefPresentationWin32Failure(handle C.int, nativeStep *C.char, hwnd C.uintptr_t, nativeError C.uint) {
	h := getActiveHost()
	if h == nil {
		return
	}
	page := h.pump.presentation.page(Handle(handle))
	step, code := C.GoString(nativeStep), uint32(nativeError)
	level := slog.LevelWarn
	if previous, ok := page.nativeFailures[step]; ok && previous == code {
		level = slog.LevelDebug
	}
	if page.nativeFailures == nil {
		page.nativeFailures = make(map[string]uint32)
	}
	page.nativeFailures[step] = code
	h.log.Log(nil, level, "browser presentation Win32 operation failed", "module", moduleBrowser, "receipt", true,
		"handle", Handle(handle), "step", step, "hwnd", uintptr(hwnd), "win32_error", code)
}
