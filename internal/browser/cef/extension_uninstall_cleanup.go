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
	"time"
)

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
