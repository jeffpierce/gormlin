//go:build windows

package cef

/*
#cgo windows LDFLAGS: -ldwmapi
#include "shim_window_chrome_windows.h"
*/
import "C"

import (
	"fmt"
	"unsafe"
)

func borderHWND(value C.HWND) uint64 { return uint64(uintptr(unsafe.Pointer(value))) }

func borderHRESULT(value C.HRESULT) string {
	return fmt.Sprintf("0x%08X", uint32(value))
}

func borderBounds(value C.RECT) Rect {
	return Rect{X: int32(value.left), Y: int32(value.top),
		W: int32(value.right - value.left), H: int32(value.bottom - value.top)}
}

//export goCefWindowBorderReceipt
func goCefWindowBorderReceipt(receipt *C.shim_window_border_receipt_t) {
	h := getActiveHost()
	if h == nil || receipt == nil {
		return
	}
	phase := map[int]string{1: "initial_window", 2: "theme_changed", 3: "composition_changed"}[int(receipt.phase)]
	outcome, fallback, warning := "native_call_succeeded", "", false
	switch {
	case receipt.target_valid == 0:
		outcome, warning = "target_unavailable", true
	case receipt.composition_hr < 0:
		outcome, fallback, warning = "composition_query_failed", "existing_native_window_retained", true
	case receipt.composition_enabled == 0:
		outcome, fallback = "composition_unavailable", "existing_native_window_retained"
	case receipt.set_attempted == 0:
		outcome, fallback, warning = "native_call_not_attempted", "existing_native_window_retained", true
	case uint32(receipt.set_hr) == 0x80070057 || uint32(receipt.set_hr) == 0x80263001:
		outcome, fallback = "unsupported_attribute_or_composition", "existing_native_window_retained"
	case receipt.set_hr < 0:
		outcome, fallback, warning = "native_border_setting_failed", "existing_native_window_retained", true
	}
	windowBefore, windowAfter := borderBounds(receipt.window_before), borderBounds(receipt.window_after)
	clientBefore, clientAfter := borderBounds(receipt.client_before), borderBounds(receipt.client_after)
	geometryObserved := receipt.bounds_before_valid != 0 && receipt.bounds_after_valid != 0
	args := []any{
		"module", moduleBrowser, "receipt", true, "phase", phase, "thread_id", h.threadID,
		"native_thread_id", uint32(receipt.owner_thread), "target_hwnd", borderHWND(receipt.hwnd),
		"attribute", "DWMWA_BORDER_COLOR", "requested_color", "DWMWA_COLOR_NONE",
		"outcome", outcome, "fallback", fallback, "target_valid", receipt.target_valid != 0,
		"composition_hresult", borderHRESULT(receipt.composition_hr), "composition_enabled", receipt.composition_enabled != 0,
		"set_attempted", receipt.set_attempted != 0, "set_hresult", borderHRESULT(receipt.set_hr),
		"border_thickness_before_hresult", borderHRESULT(receipt.width_before_hr),
		"border_thickness_after_hresult", borderHRESULT(receipt.width_after_hr),
		"border_thickness_before", uint32(receipt.width_before), "border_thickness_after", uint32(receipt.width_after),
		"border_thickness_observation", "DWM_potential_frame_width; operator_pixels_separate",
		"bounds_before_valid", receipt.bounds_before_valid != 0, "bounds_after_valid", receipt.bounds_after_valid != 0,
		"window_before", windowBefore, "window_after", windowAfter, "client_before", clientBefore, "client_after", clientAfter,
		"bounds_unit", "Win32_window_screen_and_client_coordinates",
		"geometry_unchanged", geometryObserved && windowBefore == windowAfter && clientBefore == clientAfter,
		"style_before", fmt.Sprintf("0x%08X", uint32(receipt.style_before)), "style_after", fmt.Sprintf("0x%08X", uint32(receipt.style_after)),
		"ex_style_before", fmt.Sprintf("0x%08X", uint32(receipt.ex_style_before)), "ex_style_after", fmt.Sprintf("0x%08X", uint32(receipt.ex_style_after)),
		"style_unchanged", receipt.target_valid != 0 && receipt.style_before == receipt.style_after && receipt.ex_style_before == receipt.ex_style_after,
		"foreground_before", borderHWND(receipt.foreground_before), "foreground_after", borderHWND(receipt.foreground_after),
		"focus_before", borderHWND(receipt.focus_before), "focus_after", borderHWND(receipt.focus_after),
		"capture_before", borderHWND(receipt.capture_before), "capture_after", borderHWND(receipt.capture_after),
		"focus_unchanged", receipt.target_valid != 0 && receipt.focus_before == receipt.focus_after,
		"foreground_unchanged", receipt.target_valid != 0 && receipt.foreground_before == receipt.foreground_after,
		"capture_unchanged", receipt.target_valid != 0 && receipt.capture_before == receipt.capture_after,
		"observation", "native_attribute_call_only; operator_pixels_separate",
	}
	if warning {
		h.log.Warn("cef.window.border", args...)
	} else {
		h.log.Info("cef.window.border", args...)
	}
}
