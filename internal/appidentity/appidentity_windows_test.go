//go:build windows

package appidentity

import (
	"errors"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modUser32         = windows.NewLazySystemDLL("user32.dll")
	procCreateWindow  = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow = modUser32.NewProc("DestroyWindow")
)

// hiddenTopLevel makes a never-shown top-level window to carry the shell
// properties; nothing appears on the taskbar.
func hiddenTopLevel(t *testing.T) uintptr {
	t.Helper()
	class, _ := windows.UTF16PtrFromString("STATIC")
	title, _ := windows.UTF16PtrFromString("gormlin appidentity test")
	hwnd, _, err := procCreateWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		0, 0, 0, 10, 10, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatalf("CreateWindowExW: %v", err)
	}
	t.Cleanup(func() { procDestroyWindow.Call(hwnd) })
	return hwnd
}

// The process-level id is what the taskbar uses for a Gormlin window that
// has no id of its own; the shell must read back exactly ID.
func TestSetProcessIDReadsBackGormlin(t *testing.T) {
	got, err := SetProcessID(ID)
	if err != nil {
		t.Fatalf("SetProcessID: %v", err)
	}
	if got != ID {
		t.Fatalf("process AppUserModelID read back %q, want %q", got, ID)
	}
}

// The window id is what moved a Gormlin window started under PowerShell's
// package identity back to Gormlin's taskbar button (witnessed 2026-12-01).
func TestSetWindowWritesIDAndRelaunch(t *testing.T) {
	hwnd := hiddenTopLevel(t)
	if id, err := WindowID(hwnd); err != nil || id != "" {
		t.Fatalf("fresh window id = %q, %v; want empty", id, err)
	}
	readback, step, err := SetWindow(hwnd, Window{ID: ID, RelaunchCommand: `"C:\x\gormlin.exe"`,
		RelaunchDisplayName: ID, RelaunchIcon: `C:\x\gormlin.exe,0`})
	if err != nil {
		t.Fatalf("SetWindow failed at %s: %v", step, err)
	}
	if readback != ID {
		t.Fatalf("window AppUserModelID read back %q, want %q", readback, ID)
	}
	if id, err := WindowID(hwnd); err != nil || id != ID {
		t.Fatalf("WindowID = %q, %v; want %q", id, err, ID)
	}
}

// A window that is gone reports a typed HRESULT, not a silent success.
func TestSetWindowOnDestroyedWindowFailsWithHRESULT(t *testing.T) {
	hwnd := hiddenTopLevel(t)
	procDestroyWindow.Call(hwnd)
	_, step, err := SetWindow(hwnd, Window{ID: ID})
	var hr HRESULT
	if err == nil || !errors.As(err, &hr) {
		t.Fatalf("SetWindow on a destroyed window: step %q err %v; want an HRESULT", step, err)
	}
}

// Reading the identity must not fail; when there is one it names both parts.
// (Run from the Store PowerShell this process carries PowerShell's identity.)
func TestCurrentPackageReads(t *testing.T) {
	p, err := CurrentPackage()
	if err != nil {
		t.Fatalf("CurrentPackage: %v", err)
	}
	if p.FullName != "" && p.AUMID == "" {
		t.Fatalf("package %q without an AUMID", p.FullName)
	}
	t.Logf("test process package=%q aumid=%q", p.FullName, p.AUMID)
}
