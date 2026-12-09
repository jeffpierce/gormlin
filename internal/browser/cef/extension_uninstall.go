//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_ext_uninstall.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"time"
)

const extUninstallTimeout = 10 * time.Minute

var (
	extUninstallSeq  atomic.Uint32
	extUninstallBusy atomic.Bool
)

// ExtensionUninstall invokes Chrome's uninstall API through the extensions page and awaits confirmation.
func (h *Host) ExtensionUninstall(ctx context.Context, id string) (bool, error) {
	switch runtime.GOOS {
	case "linux":
		return false, h.extensionUninstallRefusal(id, "extension_uninstall_unsupported_linux",
			"Removing extensions is not supported on Linux yet: Chrome's confirmation dialog cannot be attached to the Gormlin window here.")
	case "darwin":
		return false, h.extensionUninstallRefusal(id, "extension_uninstall_unsupported_macos",
			"Removing extensions is not supported on macOS yet")
	}
	if !extUninstallBusy.CompareAndSwap(false, true) {
		return false, errors.New("Chrome is already asking whether to remove an extension")
	}
	defer extUninstallBusy.Store(false)
	handle, err := h.extEnsure(ctx)
	if err != nil {
		return false, err
	}
	operationID := fmt.Sprintf("extension-uninstall-%d", extUninstallSeq.Add(1))
	staged := false
	defer func() {
		if !staged {
			return
		}
		if err := h.SetBounds(handle, Rect{X: extParkedAt, Y: extParkedAt, W: 1, H: 1}); err != nil {
			h.log.Warn("cef.extensions.uninstall_cleanup_failed", "module", moduleBrowser,
				"operation_id", operationID, "handle", handle, "cause", "control_page_repark_failed", "error", err)
		}
		if err := h.Show(handle, false); err != nil {
			h.log.Warn("cef.extensions.uninstall_cleanup_failed", "module", moduleBrowser,
				"operation_id", operationID, "handle", handle, "cause", "control_page_hide_failed", "error", err)
		}
	}()
	if err := h.SetBounds(handle, Rect{X: extParkedAt, Y: extParkedAt, W: extUninstallViewWidth, H: extUninstallViewHeight}); err != nil {
		return false, h.extensionUninstallRefusal(id, "extension_uninstall_view_unavailable", err.Error())
	}
	staged = true
	if err := h.Show(handle, true); err != nil {
		return false, h.extensionUninstallRefusal(id, "extension_uninstall_view_unavailable", err.Error())
	}
	box, err := h.readExtensionUninstallGeometry(ctx, handle, id)
	if err != nil {
		if ctx.Err() != nil {
			h.log.Warn("cef.extensions.uninstall_geometry_read", "module", moduleBrowser, "receipt", true,
				"operation_id", operationID, "handle", handle, "extension_id", id,
				"stage", box.Stage, "outcome", "cancelled", "cause", "caller_context_cancelled", "error", ctx.Err())
			return false, ctx.Err()
		}
		cause := "extension_uninstall_geometry_unavailable"
		if box.Stage != "" {
			cause = "extension_uninstall_selector_" + box.Stage
		}
		h.log.Warn("cef.extensions.uninstall_geometry_read", "module", moduleBrowser, "receipt", true,
			"operation_id", operationID, "handle", handle, "extension_id", id,
			"stage", box.Stage, "cause", err.Error())
		return false, h.extensionUninstallRefusal(id, cause, err.Error())
	}
	x, y, err := extUninstallClickPoint(box)
	if err != nil {
		return false, h.extensionUninstallRefusal(id, "extension_uninstall_geometry_unavailable", err.Error())
	}
	h.log.Info("cef.extensions.uninstall_geometry_read", "module", moduleBrowser, "receipt", true,
		"operation_id", operationID, "handle", handle, "extension_id", id,
		"stage", box.Stage, "x", x, "y", y, "width", box.Width, "height", box.Height)
	var native C.shim_ext_uninstall_t
	var owner C.ulonglong
	start := h.enqueueDispatch(ctx, DispatchOrdinary, nil, func() error {
		owner = C.ulonglong(h.opts.ParentHWND)
		if h.views {
			owner = C.ulonglong(C.shim_views_window_handle())
		}
		h.log.Info("cef.extensions.uninstall_owner", "module", moduleBrowser, "receipt", true,
			"operation_id", operationID, "handle", handle, "owner", uint64(owner),
			"owner_visible", C.shim_ext_uninstall_owner_visible(owner) != 0, "views", h.views)
		cause := C.shim_ext_uninstall_begin(C.int(handle), owner, &native)
		if cause != nil {
			message := C.GoString(cause)
			switch native.anchor_failure {
			case C.SHIM_EXT_UNINSTALL_OWNER_NOT_VISIBLE:
				return h.extensionUninstallRefusal(id, "main_window_not_visible", message)
			case C.SHIM_EXT_UNINSTALL_ANCHOR_FAILED:
				return h.extensionUninstallRefusal(id, "extension_uninstall_anchor_unavailable", message)
			}
			return errors.New(message)
		}
		h.log.Info("cef.extensions.uninstall_requested", "module", moduleBrowser, "receipt", true,
			"operation_id", operationID, "handle", handle, "extension_id", id, "owner", uint64(owner),
			"route", "chrome_extensions_native_input", "user_confirmation", true,
			"profile_dark", native.dark != 0)
		return nil
	})
	if _, err := start.Wait(context.Background()); err != nil {
		return false, err
	}
	defer h.finishExtensionUninstall(handle, &native)
	clickErr := h.clickExtensionUninstallRemove(ctx, operationID, handle, id, x, y, 0)
	if clickErr != nil {
		if ctx.Err() != nil {
			h.extDrop(handle, "uninstall_context_cancelled")
			h.log.Warn("cef.extensions.uninstall_input", "module", moduleBrowser, "receipt", true,
				"operation_id", operationID, "handle", handle, "extension_id", id,
				"outcome", "cancelled", "cause", "caller_context_cancelled", "error", ctx.Err())
			return false, ctx.Err()
		}
		return false, h.extensionUninstallRefusal(id, "extension_uninstall_input_failed", clickErr.Error())
	}
	dialogSource, dialogErr := h.waitForExtensionUninstallDialog(ctx, handle, owner, true)
	var lastClick extUninstallClickWitness
	lastClickObserved := false
	if errors.Is(dialogErr, errExtensionUninstallDialogMissing) {
		witness, observed, observeErr := h.readExtensionUninstallClickWitness(ctx, handle)
		lastClick, lastClickObserved = witness, observed && observeErr == nil
		h.log.Info("cef.extensions.uninstall_click_observed", "module", moduleBrowser, "receipt", true,
			"operation_id", operationID, "handle", handle, "extension_id", id,
			"observed", observed, "trusted", witness.Trusted, "remove_button_hit", witness.Button,
			"x", witness.X, "y", witness.Y, "target", witness.Target,
			"cause", extUninstallClickObservationCause(observed, witness, observeErr))
		if observeErr == nil && observed && witness.Trusted && !witness.Button {
			box, err = h.readExtensionUninstallGeometry(ctx, handle, id)
			if err == nil {
				x, y, err = extUninstallClickPoint(box)
				if err != nil {
					return false, h.extensionUninstallRefusal(id, "extension_uninstall_geometry_unavailable", err.Error())
				}
				h.log.Info("cef.extensions.uninstall_geometry_read", "module", moduleBrowser, "receipt", true,
					"operation_id", operationID, "handle", handle, "extension_id", id,
					"stage", box.Stage, "x", x, "y", y, "width", box.Width, "height", box.Height,
					"retry", 1, "cause", "trusted_click_missed_remove_button")
				clickErr = h.clickExtensionUninstallRemove(ctx, operationID, handle, id, x, y, 1)
				if clickErr == nil {
					dialogSource, dialogErr = h.waitForExtensionUninstallDialog(ctx, handle, owner, true)
					if errors.Is(dialogErr, errExtensionUninstallDialogMissing) {
						witness, observed, observeErr = h.readExtensionUninstallClickWitness(ctx, handle)
						lastClick, lastClickObserved = witness, observed && observeErr == nil
						h.log.Info("cef.extensions.uninstall_click_observed", "module", moduleBrowser, "receipt", true,
							"operation_id", operationID, "handle", handle, "extension_id", id, "attempt", 1,
							"observed", observed, "trusted", witness.Trusted, "remove_button_hit", witness.Button,
							"x", witness.X, "y", witness.Y, "target", witness.Target,
							"cause", extUninstallClickObservationCause(observed, witness, observeErr))
					}
				}
			}
			if err != nil || clickErr != nil {
				if ctx.Err() != nil {
					h.extDrop(handle, "uninstall_context_cancelled")
					h.log.Warn("cef.extensions.uninstall_retry", "module", moduleBrowser, "receipt", true,
						"operation_id", operationID, "handle", handle, "extension_id", id,
						"outcome", "cancelled", "cause", "caller_context_cancelled", "error", ctx.Err())
					return false, ctx.Err()
				}
				cause := "extension_uninstall_geometry_unavailable"
				message := err
				if clickErr != nil {
					cause = "extension_uninstall_input_failed"
					message = clickErr
				}
				h.log.Warn("cef.extensions.uninstall_retry", "module", moduleBrowser, "receipt", true,
					"operation_id", operationID, "handle", handle, "extension_id", id,
					"outcome", "refused", "cause", cause, "error", message)
				return false, h.extensionUninstallRefusal(id, cause, message.Error())
			}
		}
	}
	if dialogErr != nil {
		var notice string
		if errors.Is(dialogErr, errExtensionUninstallDialogMissing) {
			notice, _ = h.readExtensionUninstallNotice(ctx, handle)
		}
		_ = h.Do(func() error { C.shim_ext_uninstall_close_dialog(owner); return nil })
		if closeErr := h.closeExtensionUninstallControl(handle, "uninstall_confirmation_unavailable"); closeErr != nil {
			staged = false
			return false, chromeUninstallOutcomeUnknown(fmt.Sprintf("close Chrome uninstall confirmation after observation failure: %v", closeErr))
		}
		staged = false
		if ctx.Err() != nil {
			h.log.Warn("cef.extensions.uninstall_dialog", "module", moduleBrowser, "receipt", true,
				"operation_id", operationID, "handle", handle, "extension_id", id,
				"outcome", "cancelled", "cause", "caller_context_cancelled", "error", ctx.Err())
			return false, ctx.Err()
		}
		if notice != "" {
			h.log.Warn("cef.extensions.uninstall_result", "module", moduleBrowser, "receipt", true,
				"operation_id", operationID, "handle", handle, "extension_id", id,
				"outcome", "refused", "cause", "chrome_refusal_notice", "notice", notice)
			return false, h.extensionUninstallRefusal(id, "chrome_refusal_notice", notice)
		}
		cause := "extension_uninstall_confirmation_dialog_not_shown"
		message := dialogErr.Error()
		if errors.Is(dialogErr, errExtensionUninstallDialogMissing) && lastClickObserved && lastClick.Trusted && !lastClick.Button {
			cause = "extension_uninstall_remove_button_not_hit"
			message = fmt.Sprintf("Chrome's Remove button missed after one fresh-geometry retry (last target=%s at %.0f,%.0f)",
				lastClick.Target, lastClick.X, lastClick.Y)
		}
		if !errors.Is(dialogErr, errExtensionUninstallDialogMissing) {
			cause = "extension_uninstall_confirmation_observation_failed"
		}
		h.log.Warn("cef.extensions.uninstall_dialog", "module", moduleBrowser, "receipt", true,
			"operation_id", operationID, "handle", handle, "extension_id", id,
			"outcome", "not_shown", "cause", message,
			"last_click_observed", lastClickObserved, "last_click_trusted", lastClick.Trusted,
			"last_remove_button_hit", lastClick.Button, "last_click_target", lastClick.Target,
			"last_click_x", lastClick.X, "last_click_y", lastClick.Y)
		return false, h.extensionUninstallRefusal(id, cause, message)
	}
	witness, observed, observeErr := h.readExtensionUninstallClickWitness(ctx, handle)
	h.log.Info("cef.extensions.uninstall_click_observed", "module", moduleBrowser, "receipt", true,
		"operation_id", operationID, "handle", handle, "extension_id", id,
		"observed", observed, "trusted", witness.Trusted, "remove_button_hit", witness.Button,
		"x", witness.X, "y", witness.Y, "target", witness.Target,
		"cause", extUninstallClickObservationCause(observed, witness, observeErr))
	h.log.Info("cef.extensions.uninstall_dialog", "module", moduleBrowser, "receipt", true,
		"operation_id", operationID, "handle", handle, "extension_id", id,
		"outcome", "shown", "dialog_kind", dialogSource)
	if dialogSource == "native_owned_dialog" {
		parked := C.int(0)
		parkErr := h.Do(func() error { parked = C.int(C.shim_ext_uninstall_park(&native)); return nil })
		if parkErr != nil || parked == 0 {
			h.log.Warn("cef.extensions.uninstall_control_park_failed", "module", moduleBrowser, "receipt", true,
				"operation_id", operationID, "handle", handle, "error", parkErr)
			_ = h.Do(func() error { C.shim_ext_uninstall_close_dialog(owner); return nil })
			if closeErr := h.closeExtensionUninstallControl(handle, "control_page_park_failed"); closeErr != nil {
				staged = false
				return false, chromeUninstallOutcomeUnknown(fmt.Sprintf("close Chrome confirmation after control page park failure: %v", closeErr))
			}
			staged = false
			return false, h.extensionUninstallRefusal(id, "extension_uninstall_control_park_failed", "could not keep Chrome's extension control page off-screen")
		}
		h.log.Info("cef.extensions.uninstall_control_parked", "module", moduleBrowser, "receipt", true,
			"operation_id", operationID, "handle", handle, "x", native.x, "y", native.y,
			"no_activate", true, "native_confirmation_visible", true)
	}
	if _, err := h.waitForExtensionUninstallDialog(ctx, handle, owner, false); err != nil {
		_ = h.Do(func() error { C.shim_ext_uninstall_close_dialog(owner); return nil })
		cause := "uninstall_confirmation_timed_out"
		if ctx.Err() != nil {
			cause = "uninstall_context_cancelled"
		}
		if closeErr := h.closeExtensionUninstallControl(handle, cause); closeErr != nil {
			staged = false
			return false, chromeUninstallOutcomeUnknown(fmt.Sprintf("close Chrome uninstall confirmation after %s: %v", cause, closeErr))
		}
		staged = false
		h.log.Warn("cef.extensions.uninstall_dialog", "module", moduleBrowser, "receipt", true,
			"operation_id", operationID, "handle", handle, "extension_id", id,
			"outcome", "still_open", "cause", err.Error())
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, chromeUninstallConfirmationTimeout(err.Error())
	}
	state, notice, err := h.waitForExtensionUninstallOutcome(ctx, handle, id)
	if err != nil {
		return false, chromeUninstallOutcomeUnknown(err.Error())
	}
	if state {
		if notice != "" {
			h.log.Warn("cef.extensions.uninstall_result", "module", moduleBrowser, "receipt", true,
				"operation_id", operationID, "handle", handle, "extension_id", id, "outcome", "refused", "cause", "chrome_refusal_notice", "notice", notice)
			return true, chromeUninstallConfirmationRefusal(notice)
		}
		h.log.Info("cef.extensions.uninstall_result", "module", moduleBrowser, "receipt", true,
			"operation_id", operationID, "handle", handle, "extension_id", id, "outcome", "cancelled",
			"cause", "chrome_confirmation_cancelled_extension_still_present")
		return true, nil
	}
	h.log.Info("cef.extensions.uninstall_result", "module", moduleBrowser, "receipt", true,
		"operation_id", operationID, "handle", handle, "extension_id", id, "outcome", "confirmed",
		"cause", "chrome_confirmation_removed_extension_absent")
	return false, nil
}
