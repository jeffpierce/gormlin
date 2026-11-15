//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"
import (
	"context"
	"errors"
)

func (h *Host) shellFocusGuard(handle Handle) func() error {
	return func() error {
		actual, err := h.contextReadbackOnHost(handle)
		if err != nil {
			return err
		}
		if actual.Context != ShellContext {
			return errors.New("cef: close-safe focus requires the shell context")
		}
		return nil
	}
}
func (h *Host) FocusShellContext(ctx context.Context, handle Handle) error {
	_, err := h.Dispatch(ctx, DispatchLifecycle, func() error {
		if err := checkInputGuard(ctx); err != nil {
			return err
		}
		return h.shellFocusGuard(handle)()
	}, func() error { C.shim_focus(C.int(handle)); return nil }).Wait(ctx)
	return err
}
func (h *Host) ShellWindowHandle(ctx context.Context, handle Handle) (uintptr, error) {
	value := make(chan uintptr, 1)
	_, err := h.Dispatch(ctx, DispatchLifecycle, h.shellFocusGuard(handle), func() error { value <- uintptr(C.shim_get_hwnd(C.int(handle))); return nil }).Wait(ctx)
	if err != nil {
		return 0, err
	}
	return <-value, nil
}
