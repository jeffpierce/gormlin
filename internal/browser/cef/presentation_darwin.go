//go:build darwin

package cef

/*
#include "shim_presentation_mac.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"math"
)

// ApplyPresentation atomically applies content geometry, holes and visibility.
// The second error reports a recoverable presentation cause; it never vetoes
// tab identity or input. Native retries retain current state and incarnation.
func (h *Host) applyPresentationNative(handle Handle, rect Rect, holes []OcclusionRect, zoom float64, visible bool) (error, error) {
	var presentationErr error
	err := func() error {
		r := C.shim_mac_content_get(C.int(handle))
		if r == nil || r.closing != 0 {
			return errors.New("cef: native content lifetime unavailable")
		}
		if zoom <= 0 {
			zoom = float64(C.shim_mac_shell_zoom())
		}
		if math.IsNaN(zoom) || math.IsInf(zoom, 0) || zoom <= 0 {
			C.shim_mac_request_stage_rect()
			return fmt.Errorf("%w: applied shell zoom unavailable", ErrStageMeasurementPending)
		}
		if visible && zoom != float64(C.shim_mac_shell_zoom()) {
			r.geometry_pending = 1
			C.shim_mac_content_show(C.int(handle), 1)
			C.shim_mac_request_stage_rect()
			return fmt.Errorf("%w: shell zoom changed before geometry apply", ErrStageMeasurementPending)
		}
		raw := make([]C.shim_occlusion_rect_t, len(holes))
		for i, v := range holes {
			raw[i].x, raw[i].y = C.int(v.X), C.int(v.Y)
			raw[i].width, raw[i].height, raw[i].radius = C.int(v.Width), C.int(v.Height), C.int(v.Radius)
		}
		var ptr *C.shim_occlusion_rect_t
		if len(raw) != 0 {
			ptr = &raw[0]
		}
		show := C.int(0)
		if visible {
			show = 1
		}
		if C.shim_mac_content_apply(C.int(handle), C.int(rect.X), C.int(rect.Y), C.int(rect.W), C.int(rect.H), ptr, C.int(len(raw)), C.double(zoom), show) == 0 {
			presentationErr = fmt.Errorf("cef: native presentation pending: %s", C.GoString(r.failure))
		}
		return nil
	}()
	if err != nil {
		return err, nil
	}
	return err, presentationErr
}
