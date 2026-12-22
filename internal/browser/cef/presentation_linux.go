//go:build linux

package cef

/*
#include "shim.h"
#include "shim_linux_private.h"
*/
import "C"

import (
	"errors"
	"fmt"
)

// ApplyPresentation applies bounds, popup holes and visibility in one queued
// CEF UI-thread command. Linux content is a real X11 child of the CEF Views
// shell; zoom has already been reflected by the stage rectangle.
func (h *Host) applyPresentationNative(handle Handle, rect Rect, holes []OcclusionRect, _ float64, visible bool) (error, error) {
	raw := make([]C.shim_occlusion_rect_t, len(holes))
	for i, hole := range holes {
		raw[i].x, raw[i].y = C.int(hole.X), C.int(hole.Y)
		raw[i].width, raw[i].height, raw[i].radius = C.int(hole.Width), C.int(hole.Height), C.int(hole.Radius)
	}
	var presentationErr error
	err := func() error {
		state := C.shim_linux_native(C.int(handle))
		if state == nil || state.browser == 0 {
			return errors.New("cef: Linux content lifetime unavailable")
		}
		if C.shim_linux_set_bounds(C.int(handle), C.int(rect.X), C.int(rect.Y), C.int(rect.W), C.int(rect.H)) == 0 {
			return fmt.Errorf("cef: Linux native content bounds apply failed: handle=%d native_stage=%s", handle, C.GoString(C.shim_linux_owner_error_stage()))
		}
		var ptr *C.shim_occlusion_rect_t
		if len(raw) != 0 {
			ptr = &raw[0]
		}
		if C.shim_linux_set_occlusions(C.int(handle), ptr, C.int(len(raw))) == 0 {
			presentationErr = errors.New("cef: Linux native content occlusion apply failed")
		}
		show := visible && presentationErr == nil
		showValue := C.int(0)
		if show {
			showValue = 1
		}
		if C.shim_linux_show(C.int(handle), showValue) == 0 && presentationErr == nil {
			presentationErr = errors.New("cef: Linux native content visibility apply failed")
		}
		return nil
	}()
	if err != nil {
		return err, nil
	}
	return nil, presentationErr
}
