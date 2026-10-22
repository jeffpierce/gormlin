//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"fmt"
	"time"
)

// Named native wheel refusals (shim_wheel.h SHIM_WHEEL_*). Each one means the
// wheel was refused BEFORE dispatch: no wheel event reached Chromium and no
// DOM/JS scroll fallback was attempted (browser trust contract G1 refuse
// visibly, G2 never fall back). Windows/Linux CEF dispatch never refuses.
const (
	WheelContentUnavailable = "wheel_content_unavailable"
	WheelNotMainThread      = "wheel_not_main_thread"
	WheelViewNotFound       = "wheel_render_widget_view_not_found"
	WheelViewAmbiguous      = "wheel_render_widget_view_ambiguous"
	WheelEventBuildFailed   = "wheel_event_build_failed"
	WheelLocationMismatch   = "wheel_event_location_mismatch"
	WheelDisabledOnPlatform = "wheel_disabled_on_platform"
	WheelTabHidden          = "tab_hidden"
	WheelStatusUnknown      = "wheel_status_unknown"
)

var wheelStatusCodes = map[int]string{
	int(C.SHIM_WHEEL_NO_CONTENT):         WheelContentUnavailable,
	int(C.SHIM_WHEEL_NOT_MAIN_THREAD):    WheelNotMainThread,
	int(C.SHIM_WHEEL_VIEW_NOT_FOUND):     WheelViewNotFound,
	int(C.SHIM_WHEEL_VIEW_AMBIGUOUS):     WheelViewAmbiguous,
	int(C.SHIM_WHEEL_EVENT_BUILD_FAILED): WheelEventBuildFailed,
	int(C.SHIM_WHEEL_LOCATION_MISMATCH):  WheelLocationMismatch,
	int(C.SHIM_WHEEL_DISABLED):           WheelDisabledOnPlatform,
	int(C.SHIM_WHEEL_TAB_HIDDEN):         WheelTabHidden,
}

var wheelMechanisms = map[int]string{
	int(C.SHIM_WHEEL_MECH_CEF_HOST):          "cef_send_mouse_wheel_event",
	int(C.SHIM_WHEEL_MECH_COCOA_SCROLLWHEEL): "cocoa_render_widget_scroll_wheel",
	int(C.SHIM_WHEEL_MECH_REFUSE):            "refuse",
}

// WheelError is the typed cause of a refused native wheel. Detail names the
// exact native check that failed (for example multiple_connected_rwhv).
type WheelError struct {
	Code      string
	Status    int
	Mechanism string
	Detail    string
}

// RefusalCode names the refusal for callers that cannot import this package
// (the browser tool family maps it to ERR-BROWSER-INPUT-REFUSED).
func (e *WheelError) RefusalCode() string {
	if e == nil {
		return ""
	}
	return e.Code
}

func (e *WheelError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("cef: native wheel refused: %s (status=%d mechanism=%s detail=%s); "+
		"no wheel event was dispatched and no DOM/JS scroll fallback was attempted",
		e.Code, e.Status, e.Mechanism, e.Detail)
}

// dispatchMouseWheel is the one native wheel call. It runs on the CEF thread
// inside a content dispatch and returns a *DispatchError{Code: Wheel*,
// EffectStarted: false} wrapping *WheelError for every refusal.
func (h *Host) dispatchMouseWheel(handle Handle, x, y, dx, dy int32, trace *inputDispatchTrace) error {
	var report C.shim_wheel_report_t
	started := time.Now()
	status := int(C.shim_mouse_wheel(C.int(handle), C.int(x), C.int(y), C.int(dx), C.int(dy), &report))
	elapsed := time.Since(started)
	mechanism, ok := wheelMechanisms[int(report.mechanism)]
	if !ok {
		mechanism = fmt.Sprintf("unknown_%d", int(report.mechanism))
	}
	detail := "none"
	if report.detail != nil {
		detail = C.GoString(report.detail)
	}
	attrs := []any{"module", moduleBrowser, "handle", handle, "x", x, "y", y,
		"native_delta_x", dx, "native_delta_y", dy, "mechanism", mechanism,
		"status", status, "detail", detail, "elapsed_us", elapsed.Microseconds()}
	if trace != nil {
		attrs = append(attrs, "dispatch_id", trace.dispatch.ID)
		for _, attr := range trace.dispatch.Attrs {
			attrs = append(attrs, attr)
		}
	}
	if int(report.mechanism) == int(C.SHIM_WHEEL_MECH_COCOA_SCROLLWHEEL) {
		attrs = append(attrs,
			"rwhv_candidates", int(report.candidates), "rwhv_connected", int(report.connected),
			"rwhv_unhidden", int(report.unhidden), "chosen_hidden", report.chosen_hidden != 0,
			"view_has_window", report.has_window != 0, "event_has_window", report.event_has_window != 0,
			"view_size", []float64{float64(report.view_width), float64(report.view_height)},
			"window_point", []float64{float64(report.window_x), float64(report.window_y)},
			"event_point", []float64{float64(report.event_x), float64(report.event_y)},
			"point_delta", []int64{int64(report.point_delta_x), int64(report.point_delta_y)})
	}
	if status == int(C.SHIM_WHEEL_OK) {
		h.log.Debug("cef.input.wheel.dispatched", attrs...)
		return nil
	}
	code, ok := wheelStatusCodes[status]
	if !ok {
		code = WheelStatusUnknown
	}
	attrs = append(attrs, "receipt", true, "decision", "refused", "error_code", code,
		"cause", detail, "effect_started", false)
	h.log.Info("cef.input.wheel.refused", attrs...)
	return &DispatchError{Code: code, EffectStarted: false,
		Cause: &WheelError{Code: code, Status: status, Mechanism: mechanism, Detail: detail}}
}
