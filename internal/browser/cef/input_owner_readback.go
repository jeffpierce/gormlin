//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

func (h *Host) logOwnerPresentation(handle Handle, phase string) {
	var r C.shim_owner_readback_t
	if C.shim_owner_readback(C.int(handle), &r) == 0 || r.active == 0 {
		return
	}
	h.log.Info("cef.input_owner.presentation", "module", moduleBrowser, "handle", handle, "phase", phase,
		"browser_hwnd", uint64(r.browser), "overlay_hwnd", uint64(r.overlay), "parent_hwnd", uint64(r.parent),
		"browser_visible", r.browser_visible != 0, "browser_enabled", r.browser_enabled != 0,
		"overlay_visible", r.overlay_visible != 0, "overlay_prev", uint64(r.overlay_prev), "browser_prev", uint64(r.browser_prev),
		"screen_bounds", []int{int(r.x), int(r.y), int(r.width), int(r.height)}, "target", []int{int(r.target_x), int(r.target_y)},
		"region_type", int(r.region_type), "region_bounds", []int{int(r.region_left), int(r.region_top), int(r.region_right), int(r.region_bottom)},
		"paint_count", uint64(r.paint_count), "paint_clip_type", int(r.paint_clip_type),
		"paint_bounds", []int{int(r.paint_left), int(r.paint_top), int(r.paint_right), int(r.paint_bottom)})
}
