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
	if kind := int(C.shim_browser_context_kind(C.int(handle))); kind != 1 && kind != 5 { // page browsers
		return nil
	}
	return &DispatchError{Code: "shutting_down",
		EffectStarted: false, Cause: errors.New("cef: content mutation refused while native shell close is pending")}
}
