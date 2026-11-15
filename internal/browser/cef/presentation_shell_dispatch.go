//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_views_private.h"
*/
import "C"
import "context"

// fixedShellPresentation admits only fixed shell measurement/remeasure code.
// A close-context opt-in never becomes generic content or script admission.
func (h *Host) fixedShellPresentation(ctx context.Context, handle Handle, fn func() error) error {
	admission := DispatchOrdinary
	var a *ShutdownAttempt
	if ctx != nil {
		a, _ = ctx.Value(closePresentationKey{}).(*ShutdownAttempt)
	}
	if a != nil {
		admission = DispatchLifecycle
	}
	_, err := h.Dispatch(ctx, admission, func() error {
		if err := checkInputGuard(ctx); err != nil {
			return err
		}
		actual := Handle(C.g_shell_handle)
		if actual <= 0 || (handle != 0 && actual != handle) {
			return ErrCloseTargetGone
		}
		if err := h.shellFocusGuard(actual)(); err != nil {
			return err
		}
		if a == nil {
			return nil
		}
		if a.host != h || h.ValidateShutdownAttempt(a) != nil {
			return ErrCloseDeclined
		}
		if o, _ := a.Observe(); o.Declined || o.NativeCallEntered {
			return ErrCloseDeclined
		}
		var s C.shim_lifecycle_snapshot_t
		C.shim_lifecycle_snapshot(&s)
		if uint64(s.epoch) != a.id.epoch || uint64(s.attempt) != a.id.sequence || s.phase != C.SHIM_LIFE_CLOSING || s.declined != 0 || s.shell_permitted != 0 {
			return ErrCloseDeclined
		}
		return nil
	}, fn).Wait(ctx)
	return err
}
