//go:build linux

package cef

/*
#include "shim_browser_gate_linux.h"
*/
import "C"

import "errors"

func (h *Host) refuseNativeCloseContent(handle Handle) error {
	if h == nil || !h.nativeClosePending() {
		return nil
	}
	if int(C.shim_browser_context_kind(C.int(handle))) != 1 {
		return nil
	}
	return &DispatchError{Code: "shutting_down", Retryable: true,
		EffectStarted: false, Cause: errors.New("cef: content mutation refused while native shell close is pending")}
}
