//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_views_private.h"
*/
import "C"

import (
	"context"
	"fmt"
)

// AppliedShellZoom reads the same native state/epoch as zoom commands. It must
// never infer a projection from a requested preference or an earlier DOM box.
func (h *Host) AppliedShellZoom(ctx context.Context) (float64, uint64, error) {
	done := make(chan ZoomState, 1)
	err := h.fixedShellPresentation(ctx, 0, func() error {
		var native C.shim_zoom_state_t
		if code := int(C.shim_zoom_observe(C.int(C.g_shell_handle), &native)); code != 0 {
			return zoomNativeError(code, false)
		}
		observed, err := zoomState(native)
		if err == nil {
			done <- observed
		}
		return err
	})
	if err != nil {
		return 0, 0, err
	}
	observed := <-done
	return observed.Factor, observed.Epoch, nil
}

// Only fixed shell code and numeric native readback enter this event. The shell
// measures its current DOM after receiving it; no page-supplied code is run.
func (h *Host) RequestStageRemeasure() error {
	return h.RequestStageRemeasureContext(context.Background())
}
func (h *Host) RequestStageRemeasureContext(ctx context.Context) error {
	return h.fixedShellPresentation(ctx, 0, func() error {
		var native C.shim_zoom_state_t
		if code := int(C.shim_zoom_observe(C.int(C.g_shell_handle), &native)); code != 0 {
			return zoomNativeError(code, false)
		}
		observed, err := zoomState(native)
		if err != nil {
			return err
		}
		script := fmt.Sprintf("window.dispatchEvent(new CustomEvent('gormlin:stage-remeasure',{detail:{epoch:'%d',zoom:%.17g}}))", observed.Epoch, observed.Factor)
		units := utf16Units(script)
		C.shim_eval_js(C.int(C.g_shell_handle), u16ptr(units), C.int(len(units)))
		return nil
	})
}
