//go:build windows

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"errors"
	"os"

	"github.com/jeffpierce/gormlin/internal/appidentity"
)

// goCefShellWindowNative runs on the UI thread when the shell top-level's
// HWND exists, before it is shown. Its PKEY_AppUserModel_ID puts the window
// under Gormlin's taskbar button even when the process inherited another
// app's package identity, which the process-level id does not override.
//
//export goCefShellWindowNative
func goCefShellWindowNative(hwnd C.uintptr_t) {
	h := getActiveHost()
	if h == nil {
		return
	}
	exe, exeErr := os.Executable()
	w := appidentity.Window{ID: appidentity.ID}
	if exeErr == nil {
		w.RelaunchCommand = `"` + exe + `"`
		w.RelaunchDisplayName = appidentity.ID
		w.RelaunchIcon = exe + ",0"
	}
	readback, step, err := appidentity.SetWindow(uintptr(hwnd), w)
	if err == nil && readback != appidentity.ID {
		err = errors.New("read back " + readback)
	}
	if err != nil {
		var hr appidentity.HRESULT
		hresult := ""
		if errors.As(err, &hr) {
			hresult = hr.Hex()
		}
		h.log.Error("cef.views.shell_window.app_user_model_id failed", "module", moduleBrowser, "receipt", true,
			"aumid", appidentity.ID, "route", "SHGetPropertyStoreForWindow", "step", step, "hresult", hresult,
			"error", err.Error(), "hwnd", uintptr(hwnd),
			"effect", "the taskbar groups this window by the process's id or inherited package identity, not under Gormlin")
		return
	}
	relaunch := w.RelaunchCommand
	if exeErr != nil {
		relaunch = "unset: " + exeErr.Error()
	}
	h.log.Info("cef.views.shell_window.app_user_model_id", "module", moduleBrowser, "receipt", true,
		"aumid", readback, "route", "SHGetPropertyStoreForWindow", "result", "applied",
		"relaunch_command", relaunch, "hwnd", uintptr(hwnd))
}
