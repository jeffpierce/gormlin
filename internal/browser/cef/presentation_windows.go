//go:build windows

package cef

/*
#include "shim.h"
*/
import "C"
import (
	"errors"
	"fmt"
)

func (h *Host) applyPresentationNative(handle Handle, rect Rect, holes []OcclusionRect, _ float64, visible bool) (error, error) {
	const max = 1<<31 - 1
	const min = -1 << 31
	fits := func(v int) bool { return v >= min && v <= max }
	if len(holes) > max {
		return errors.New("cef: window occlusion count exceeds native integer range"), nil
	}
	raw := make([]C.shim_occlusion_rect_t, len(holes))
	for i, v := range holes {
		if !fits(v.X) || !fits(v.Y) || !fits(v.Width) || !fits(v.Height) || !fits(v.Radius) {
			return errors.New("cef: window occlusion coordinate exceeds native integer range"), nil
		}
		raw[i].x, raw[i].y = C.int(v.X), C.int(v.Y)
		raw[i].width, raw[i].height, raw[i].radius = C.int(v.Width), C.int(v.Height), C.int(v.Radius)
	}
	var nativeError C.uint
	if C.shim_set_bounds(C.int(handle), C.int(rect.X), C.int(rect.Y), C.int(rect.W), C.int(rect.H), &nativeError) == 0 {
		return fmt.Errorf("cef: native bounds apply failed: step=SetWindowPos handle=%d win32_error=%d", handle, uint32(nativeError)), nil
	}
	var ptr *C.shim_occlusion_rect_t
	if len(raw) > 0 {
		ptr = &raw[0]
	}
	var presentation error
	if C.shim_set_window_occlusions(C.int(handle), ptr, C.int(len(raw))) == 0 {
		presentation = errors.New("cef: native window occlusion apply failed")
	}
	show := 0
	if visible && presentation == nil {
		show = 1
	}
	C.shim_show(C.int(handle), C.int(show))
	return nil, presentation
}
