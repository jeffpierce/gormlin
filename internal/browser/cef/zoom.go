//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"math"
)

// ZoomState is native CEF readback. Factor uses Chromium's 1.2^level scale.
type ZoomState struct {
	Level        float64
	DefaultLevel float64
	Factor       float64
	Epoch        uint64
}

// ObserveZoom reads current and default zoom on CEF's owning UI thread.
func (h *Host) ObserveZoom(ctx context.Context, handle Handle) (ZoomState, error) {
	result := make(chan ZoomState, 1)
	err := h.DoContext(ctx, func() error {
		var native C.shim_zoom_state_t
		if code := int(C.shim_zoom_observe(C.int(handle), &native)); code != 0 {
			return zoomNativeError(code, false)
		}
		state, err := zoomState(native)
		if err != nil {
			return err
		}
		result <- state
		return nil
	})
	if err != nil {
		return ZoomState{}, err
	}
	return <-result, nil
}

// ZoomContext applies one CEF zoom command and reads back the actual level in
// the same UI-thread unit. restore uses CEF's exact set_zoom_level API.
func (h *Host) ZoomContext(ctx context.Context, handle Handle, action string, restore *float64) (ZoomState, error) {
	command := C.int(0)
	var restoreLevel float64
	switch action {
	case "in":
		command = C.SHIM_ZOOM_IN
	case "out":
		command = C.SHIM_ZOOM_OUT
	case "reset":
		command = C.SHIM_ZOOM_RESET
	case "restore":
		if restore == nil || math.IsNaN(*restore) || math.IsInf(*restore, 0) {
			return ZoomState{}, &DispatchError{Code: "invalid_zoom_restore", Cause: errors.New("cef: restore level must be finite")}
		}
		factor := math.Pow(1.2, *restore)
		if math.IsNaN(factor) || math.IsInf(factor, 0) || factor <= 0 {
			return ZoomState{}, &DispatchError{Code: "invalid_zoom_restore", Cause: errors.New("cef: restore level has no finite positive scale")}
		}
		command, restoreLevel = C.SHIM_ZOOM_RESTORE, *restore
	default:
		return ZoomState{}, &DispatchError{Code: "invalid_zoom_action", Cause: fmt.Errorf("cef: unknown zoom action %q", action)}
	}
	result := make(chan ZoomState, 1)
	err := h.DoHandleMutationContext(ctx, handle, func() error {
		if err := checkNativeInput(ctx, handle); err != nil {
			return err
		}
		var native C.shim_zoom_state_t
		if code := int(C.shim_zoom_apply(C.int(handle), command, C.double(restoreLevel), &native)); code != 0 {
			return zoomNativeError(code, code == 4)
		}
		state, err := zoomState(native)
		if err != nil {
			return err
		}
		result <- state
		return nil
	})
	if err != nil {
		return ZoomState{}, err
	}
	return <-result, nil
}

func zoomState(native C.shim_zoom_state_t) (ZoomState, error) {
	level, defaultLevel := float64(native.level), float64(native.default_level)
	factor := math.Pow(1.2, level)
	if math.IsNaN(level) || math.IsInf(level, 0) || math.IsNaN(defaultLevel) || math.IsInf(defaultLevel, 0) ||
		math.IsNaN(factor) || math.IsInf(factor, 0) || factor <= 0 {
		return ZoomState{}, &DispatchError{Code: "zoom_readback_invalid", EffectStarted: true, Cause: errors.New("cef: invalid zoom readback")}
	}
	return ZoomState{Level: level, DefaultLevel: defaultLevel, Factor: factor, Epoch: uint64(native.epoch)}, nil
}

func zoomNativeError(code int, effectStarted bool) error {
	switch code {
	case 1:
		return &DispatchError{Code: "zoom_browser_unavailable", EffectStarted: false, Cause: errors.New("cef: browser host unavailable")}
	case 2:
		return &DispatchError{Code: "invalid_zoom_action", EffectStarted: false, Cause: errors.New("cef: invalid native zoom action")}
	case 3:
		return &DispatchError{Code: "zoom_unavailable", EffectStarted: false, Cause: errors.New("cef: native zoom command unavailable")}
	case 4:
		return &DispatchError{Code: "zoom_readback_invalid", EffectStarted: effectStarted, Cause: errors.New("cef: invalid native zoom readback")}
	default:
		return &DispatchError{Code: "zoom_native_failed", EffectStarted: effectStarted, Cause: fmt.Errorf("cef: unknown native zoom result %d", code)}
	}
}
