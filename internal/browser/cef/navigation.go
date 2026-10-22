//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import "errors"

// Native navigation methods are deliberately separate from events.go: these
// calls all marshal through Host.Do and never emulate browser chrome with JS.
func (h *Host) Back(handle Handle) error {
	return h.DoContent(func() error {
		if C.shim_go_back(C.int(handle)) == 0 {
			return errors.New("cef: no back history")
		}
		return nil
	})
}

func (h *Host) Forward(handle Handle) error {
	return h.DoContent(func() error {
		if C.shim_go_forward(C.int(handle)) == 0 {
			return errors.New("cef: no forward history")
		}
		return nil
	})
}

func (h *Host) Reload(handle Handle) error {
	return h.DoContent(func() error { C.shim_reload(C.int(handle)); return nil })
}

func (h *Host) StopLoad(handle Handle) error {
	return h.DoContent(func() error { C.shim_stop_load(C.int(handle)); return nil })
}

func (h *Host) CanGoBack(handle Handle) (bool, error) {
	var result bool
	err := h.Do(func() error { result = C.shim_can_go_back(C.int(handle)) != 0; return nil })
	return result, err
}

func (h *Host) CanGoForward(handle Handle) (bool, error) {
	var result bool
	err := h.Do(func() error { result = C.shim_can_go_forward(C.int(handle)) != 0; return nil })
	return result, err
}
