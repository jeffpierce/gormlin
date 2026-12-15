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
	"time"
)

var errExtensionUninstallDialogAmbiguous = errors.New("more than one new owned popup could be Chrome's uninstall confirmation")

// logExtensionUninstallDialogIdentity records the decision that fixes which
// native window is the confirmation. An ambiguous sighting is an error: the
// caller retires the control browser and no popup is messaged.
func (h *Host) logExtensionUninstallDialogIdentity(handle Handle, native *C.shim_ext_uninstall_t, before C.ulonglong, shown C.int) error {
	if shown < 0 {
		h.log.Warn("cef.extensions.uninstall_dialog_identity", "module", moduleBrowser, "receipt", true,
			"handle", handle, "outcome", "ambiguous", "candidates", uint(native.dialog_candidates),
			"effect", "control_browser_retired_no_popup_messaged")
		return errExtensionUninstallDialogAmbiguous
	}
	if before == 0 && native.dialog != 0 {
		h.log.Info("cef.extensions.uninstall_dialog_identity", "module", moduleBrowser, "receipt", true,
			"handle", handle, "outcome", "recorded", "dialog", uint64(native.dialog),
			"thread", uint64(native.dialog_thread), "candidates", uint(native.dialog_candidates))
	}
	return nil
}

func extUninstallObservationCause(err error) string {
	if errors.Is(err, errExtensionUninstallDialogAmbiguous) {
		return "extension_uninstall_confirmation_ambiguous"
	}
	return "extension_uninstall_confirmation_observation_failed"
}

func (h *Host) finishExtensionUninstall(handle Handle, native *C.shim_ext_uninstall_t) {
	if err := h.Do(func() error {
		C.shim_ext_uninstall_end(C.int(handle), native)
		if native.restore_failed != 0 {
			return errors.New("could not park the extension control window")
		}
		return nil
	}); err != nil {
		h.log.Warn("cef.extensions.uninstall_cleanup_failed", "module", moduleBrowser,
			"handle", handle, "cause", "control_page_restore_failed", "error", err)
	}
}

func (h *Host) logExtensionUninstallClick(operationID string, handle Handle, id string, witness extUninstallClickWitness, observed bool, err error, attempt int) {
	h.log.Info("cef.extensions.uninstall_click_observed", "module", moduleBrowser, "receipt", true,
		"operation_id", operationID, "handle", handle, "extension_id", id, "attempt", attempt,
		"observed", observed, "trusted", witness.Trusted, "remove_button_hit", witness.Button,
		"x", witness.X, "y", witness.Y, "target", witness.Target,
		"cause", extUninstallClickObservationCause(observed, witness, err))
}

func (h *Host) closeExtensionUninstallNativeDialog(owner C.ulonglong, native *C.shim_ext_uninstall_t, operationID string, handle Handle, id, stage string) error {
	result := C.int(0)
	err := h.Do(func() error {
		result = C.int(C.shim_ext_uninstall_close_dialog(owner, native))
		return nil
	})
	h.log.Info("cef.extensions.uninstall_dialog_close", "module", moduleBrowser, "receipt", true,
		"operation_id", operationID, "handle", handle, "extension_id", id, "stage", stage,
		"found", result != 0, "closed", result == 1, "recorded_dialog", uint64(native.dialog), "error", err)
	if err != nil {
		return fmt.Errorf("close Chrome uninstall confirmation at %s: %w", stage, err)
	}
	if result < 0 {
		return fmt.Errorf("Chrome uninstall confirmation was found but could not be closed at %s", stage)
	}
	return nil
}

func (h *Host) closeExtensionUninstallControl(handle Handle, cause string) error {
	x := extControl
	x.mu.Lock()
	if x.handle == handle {
		x.handle = 0
	}
	delete(x.loaded, handle)
	x.mu.Unlock()
	h.log.Warn("cef.extensions.control.dropped", "effect", "extension_control_page_closed", "module", moduleBrowser,
		"handle", handle, "cause", cause)
	h.extUnbind(handle)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.Close(ctx, handle); err != nil {
		h.log.Warn("cef.extensions.control.close_failed", "effect", "control_page_left_open", "module", moduleBrowser,
			"handle", handle, "error", err)
		return err
	}
	return nil
}
