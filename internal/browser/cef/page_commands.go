//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"fmt"
	"runtime"
)

// Navigate loads url in handle.
func (h *Host) Navigate(handle Handle, url string) error {
	return h.DoHandleMutation(handle, func() error {
		u := utf16Units(url)
		accepted := C.shim_load_url(C.int(handle), u16ptr(u), C.int(len(u)))
		runtime.KeepAlive(u)
		if accepted == 0 {
			return fmt.Errorf("cef: navigation refused: handle=%d main frame unavailable", handle)
		}
		return nil
	})
}

// Eval runs js in handle for measurement/read-only purposes (T3: never
// dispatches input; see shim_input.c's shim_eval_js doc for the same rule on
// the C side). Results, if any, come back over the console event channel.
func (h *Host) Eval(handle Handle, js string) error {
	if err := h.refuseRendererGone(handle, "eval"); err != nil {
		return err
	}
	return h.DoHandleMutation(handle, func() error {
		u := utf16Units(js)
		C.shim_eval_js(C.int(handle), u16ptr(u), C.int(len(u)))
		return nil
	})
}

// Focus gives handle's browser input focus (shim_focus -> set_focus). Typing
// into a page requires the browser to hold focus for key events to route.
func (h *Host) Focus(handle Handle) error {
	if err := h.refuseRendererGone(handle, "focus"); err != nil {
		return err
	}
	return h.DoHandleMutation(handle, func() error {
		C.shim_focus(C.int(handle))
		return nil
	})
}
