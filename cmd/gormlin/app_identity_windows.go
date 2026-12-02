//go:build windows

package main

import (
	"errors"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/appidentity"
)

// Gormlin is an unpackaged desktop app. A process started by a packaged app
// (Start-Process from the Microsoft Store PowerShell) inherits that app's
// package identity and AppUserModelID; the taskbar files the window under
// that app's button, and every program Gormlin then runs inherits the
// identity too (wsl.exe error 759, cmd -> pwsh "Access is denied"). The main
// process reads its identity and sets Gormlin's explicit process
// AppUserModelID before any window exists; boot logs both once the log is
// open. The shell window's own id (internal/browser/cef) is what moves the
// button back to Gormlin under an inherited identity.

const aumidApplyRoute = "SetCurrentProcessExplicitAppUserModelID"

var (
	processAppIdentityOnce     sync.Once
	processAppIdentityObserved appIdentityState
)

// appIdentityState is what the main process saw and did about its identity.
type appIdentityState struct {
	pkg      appidentity.Package
	readErr  error
	applied  string // the explicit AppUserModelID read back after setting it
	applyErr error
}

// applyProcessAppIdentity runs once in the main process, after the CEF
// subprocess gate and before any window. CEF children never reach it.
func applyProcessAppIdentity() {
	processAppIdentityOnce.Do(func() {
		s := &processAppIdentityObserved
		s.pkg, s.readErr = appidentity.CurrentPackage()
		s.applied, s.applyErr = appidentity.SetProcessID(appidentity.ID)
		if s.applyErr == nil && s.applied != appidentity.ID {
			s.applyErr = errors.New("read back " + s.applied + " after setting " + appidentity.ID)
		}
	})
}

// reportAppIdentity logs what applyProcessAppIdentity saw, once the log is
// open. A caller that never ran it applies it here.
func reportAppIdentity(logger *slog.Logger) {
	applyProcessAppIdentity()
	logAppIdentity(logger, processAppIdentityObserved)
}

func logAppIdentity(logger *slog.Logger, s appIdentityState) {
	const stage = "app-identity"
	var callErr *appidentity.CallError
	switch {
	case s.readErr != nil && errors.As(s.readErr, &callErr):
		logger.Error("could not read this process's package identity", "module", "cli", "receipt", true, "stage", stage,
			"call", callErr.Call, "errno", uint32(callErr.Errno), "error", s.readErr.Error(), "package_full_name", s.pkg.FullName,
			"effect", "a foreign package identity inherited from the launcher would go unreported")
	case s.readErr != nil:
		logger.Error("could not read this process's package identity", "module", "cli", "receipt", true, "stage", stage,
			"error", s.readErr.Error(), "package_full_name", s.pkg.FullName,
			"effect", "a foreign package identity inherited from the launcher would go unreported")
	case s.pkg.FullName != "":
		logger.Error("Gormlin is running under another app's package identity", "module", "cli", "receipt", true, "stage", stage,
			"package_full_name", s.pkg.FullName, "package_aumid", s.pkg.AUMID, "process_aumid", s.applied,
			"cause", "Gormlin is unpackaged; it inherited the identity of the packaged app that started it (for example Start-Process from the Microsoft Store PowerShell)",
			"effect", "every program Gormlin runs (exec, wsl.exe, cmd, pwsh) inherits this identity and can fail (wsl.exe error 759, Access is denied); any Gormlin window without its own AppUserModelID is filed under that app's taskbar button",
			"fix", "quit Gormlin and start it from its Start menu or taskbar shortcut or Explorer, or launch it with WMI Win32_Process Create; never Start-Process from the Store PowerShell")
	default:
		logger.Debug("process has no package identity", "module", "cli", "stage", stage, "result", "unpackaged")
	}
	if s.applyErr != nil {
		var hr appidentity.HRESULT
		hresult := ""
		if errors.As(s.applyErr, &hr) {
			hresult = hr.Hex()
		}
		logger.Error("could not set Gormlin's process AppUserModelID", "module", "cli", "receipt", true, "stage", "app-user-model-id",
			"aumid", appidentity.ID, "route", aumidApplyRoute, "hresult", hresult, "error", s.applyErr.Error(), "readback", s.applied,
			"effect", "windows without their own AppUserModelID group by executable path or inherited identity instead of under Gormlin")
		return
	}
	logger.Info("boot receipt", "module", "cli", "receipt", true, "stage", "app-user-model-id",
		"aumid", s.applied, "route", aumidApplyRoute, "result", "applied")
}
