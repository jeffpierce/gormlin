//go:build windows

package appidentity

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ID is Gormlin's AppUserModelID. internal/alerts/toast_windows.go registers
// the same id under HKCU\Software\Classes\AppUserModelId for notifications.
const ID = "Gormlin"

const (
	appmodelErrorNoPackage     = 15700 // APPMODEL_ERROR_NO_PACKAGE
	appmodelErrorNoApplication = 15703 // APPMODEL_ERROR_NO_APPLICATION
)

var (
	modKernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procGetCurrentPackageName = modKernel32.NewProc("GetCurrentPackageFullName")
	procGetCurrentAppModelID  = modKernel32.NewProc("GetCurrentApplicationUserModelId")
	modShell32                = windows.NewLazySystemDLL("shell32.dll")
	procSetExplicitAppModelID = modShell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
	procGetExplicitAppModelID = modShell32.NewProc("GetCurrentProcessExplicitAppUserModelID")
)

// HRESULT is a failed shell call, rendered as 0x%08X.
type HRESULT uintptr

func (h HRESULT) Error() string {
	return fmt.Sprintf("HRESULT 0x%08X: %v", uint32(h), windows.Errno(h))
}

// Hex is the HRESULT as the receipt names it.
func (h HRESULT) Hex() string { return fmt.Sprintf("0x%08X", uint32(h)) }

// Package is this process's package identity. FullName is empty when the
// process has none, which is the normal state for Gormlin.
type Package struct {
	FullName string
	AUMID    string
}

// CallError names the Windows call that failed and its Win32 error code.
type CallError struct {
	Call  string
	Errno windows.Errno
}

func (e *CallError) Error() string {
	return fmt.Sprintf("%s: errno %d: %v", e.Call, uintptr(e.Errno), e.Errno)
}

// CurrentPackage reads the package identity of this process.
func CurrentPackage() (Package, error) {
	var p Package
	name, found, err := currentString(procGetCurrentPackageName, appmodelErrorNoPackage)
	if err != nil || !found {
		return p, err
	}
	p.FullName = name
	p.AUMID, _, err = currentString(procGetCurrentAppModelID, appmodelErrorNoApplication)
	return p, err
}

// currentString calls one GetCurrent* appmodel function, whose contract is
// (UINT32 *length, PWSTR buffer) -> Win32 error code. found is false when the
// process has none (the none code).
func currentString(proc *windows.LazyProc, none uintptr) (string, bool, error) {
	if err := proc.Find(); err != nil {
		return "", false, err
	}
	var n uint32
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(&n)), 0)
	switch {
	case r == none:
		return "", false, nil
	case r != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || n == 0:
		return "", false, &CallError{Call: proc.Name, Errno: windows.Errno(r)}
	}
	buf := make([]uint16, n)
	if r, _, _ = proc.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&buf[0]))); r != 0 {
		return "", false, &CallError{Call: proc.Name, Errno: windows.Errno(r)}
	}
	return windows.UTF16ToString(buf), true, nil
}

// SetProcessID sets the process's explicit AppUserModelID and returns what
// the shell reads back. Call it before the process shows any window.
func SetProcessID(id string) (string, error) {
	for _, proc := range []*windows.LazyProc{procSetExplicitAppModelID, procGetExplicitAppModelID} {
		if err := proc.Find(); err != nil {
			return "", err
		}
	}
	text, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return "", err
	}
	if hr, _, _ := procSetExplicitAppModelID.Call(uintptr(unsafe.Pointer(text))); int32(hr) < 0 {
		return "", HRESULT(hr)
	}
	return ProcessID()
}

// ProcessID reads the process's explicit AppUserModelID.
func ProcessID() (string, error) {
	if err := procGetExplicitAppModelID.Find(); err != nil {
		return "", err
	}
	var out *uint16
	if hr, _, _ := procGetExplicitAppModelID.Call(uintptr(unsafe.Pointer(&out))); int32(hr) < 0 {
		return "", HRESULT(hr)
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(out))
	return windows.UTF16PtrToString(out), nil
}
