//go:build windows

package shell

import (
	"syscall"

	"golang.org/x/sys/windows"
)

// These are readback helpers for the CEF-owned HWND. They do not create a
// Gormlin window or run a second message pump.
var (
	user32                  = syscall.NewLazyDLL("user32.dll")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procIsChild             = user32.NewProc("IsChild")
	procGetDpiForWindow     = user32.NewProc("GetDpiForWindow")
)

type rect struct {
	left, top, right, bottom int32
}

func dpiForWindow(hwnd windows.HWND) uint32 {
	value, _, _ := procGetDpiForWindow.Call(uintptr(hwnd))
	if value == 0 {
		return 96
	}
	return uint32(value)
}
