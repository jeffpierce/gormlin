//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"
import "context"

// JSDialogFocusContext narrows native effects to a still-held exact callback.
// The guard is evaluated only on the CEF UI thread, never by a UI waiter.
func (h *Host) JSDialogFocusContext(ctx context.Context, id uint64) context.Context {
	return WithAdditionalInputGuard(ctx, func() error {
		if C.shim_jsdialog_pending(C.ulonglong(id)) == 0 {
			return ErrJSDialogGone
		}
		return nil
	})
}
func (h *Host) dialogPageGuard(ctx context.Context, handle Handle) func() error {
	key, ok := h.BrowserKey(handle)
	return func() error {
		if err := checkInputGuard(ctx); err != nil {
			return err
		}
		if !ok || key.epoch != h.life.epoch || uint64(C.shim_lifecycle_browser_key(C.int(handle))) != key.token {
			return ErrCloseTargetGone
		}
		return nil
	}
}
func (h *Host) SetPageInputContext(ctx context.Context, handle Handle, enabled bool) (bool, error) {
	result := make(chan bool, 1)
	_, err := h.Dispatch(ctx, DispatchLifecycle, h.dialogPageGuard(ctx, handle), func() error {
		on := C.int(0)
		if enabled {
			on = 1
		}
		result <- C.shim_linux_page_input(C.int(handle), on) == 1
		return nil
	}).Wait(ctx)
	if err != nil {
		return false, err
	}
	return <-result, nil
}
func (h *Host) PageFocusOwnerContext(ctx context.Context, handle Handle, release bool) (string, string, error) {
	result := make(chan int, 1)
	_, err := h.Dispatch(ctx, DispatchLifecycle, h.dialogPageGuard(ctx, handle), func() error {
		rel := C.int(0)
		if release {
			rel = 1
		}
		result <- int(C.shim_linux_page_focus(C.int(handle), rel))
		return nil
	}).Wait(ctx)
	if err != nil {
		return "unavailable", "unavailable", err
	}
	r := <-result
	if r < 0 {
		return "unavailable", "unavailable", nil
	}
	before, after := "shell_or_other", "shell_or_other"
	if r&1 != 0 {
		before = "page_view"
	}
	if !release {
		after = before
	} else if r&2 != 0 {
		after = "page_view"
	}
	return before, after, nil
}
