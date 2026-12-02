//go:build windows

package appidentity

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The window properties beat an inherited package identity: witnessed
// 2026-12-01 on Windows 11, a Gormlin window started by Start-Process from the
// Microsoft Store PowerShell stayed under PowerShell's taskbar button with the
// process-level id set, and moved to Gormlin's button once its window carried
// PKEY_AppUserModel_ID.

// Window describes the shell properties set on one top-level window. The
// relaunch fields make a pinned button start Gormlin rather than whatever
// the taskbar would guess from the process.
type Window struct {
	ID                  string
	RelaunchCommand     string // full command line, quoted executable first
	RelaunchDisplayName string
	RelaunchIcon        string // "path,index"
}

const (
	vtLPWSTR          = 31
	pidRelaunchCmd    = 2
	pidRelaunchIcon   = 3
	pidRelaunchName   = 4
	pidAppUserModelID = 5
)

// fmtidAppUserModel is the PKEY_AppUserModel_* format id.
var fmtidAppUserModel = windows.GUID{Data1: 0x9F4C2855, Data2: 0x9F79, Data3: 0x4B39,
	Data4: [8]byte{0xA8, 0xD0, 0xE1, 0xD4, 0x2D, 0xE1, 0xD5, 0xF3}}

var iidIPropertyStore = windows.GUID{Data1: 0x886D8EEB, Data2: 0x8CF2, Data3: 0x4446,
	Data4: [8]byte{0x8D, 0x02, 0xCD, 0xBA, 0x1D, 0xBD, 0xCF, 0x99}}

var (
	procWindowPropertyStore = modShell32.NewProc("SHGetPropertyStoreForWindow")
	procPropVariantClear    = windows.NewLazySystemDLL("ole32.dll").NewProc("PropVariantClear")
)

type propertyKey struct {
	fmtid windows.GUID
	pid   uint32
}

// propVariant is the 24-byte PROPVARIANT, used here only as VT_LPWSTR.
type propVariant struct {
	vt       uint16
	reserved [3]uint16
	text     *uint16
	pad      uintptr
}

type propertyStore struct{ vtbl *propertyStoreVtbl }

type propertyStoreVtbl struct {
	queryInterface, addRef, release           uintptr
	getCount, getAt, getValue, setValue, done uintptr // done is Commit
}

// SetWindow writes w onto hwnd's property store, relaunch properties first
// and the id last, and returns the id the window reads back. step names the
// property that failed.
func SetWindow(hwnd uintptr, w Window) (readback string, step string, err error) {
	store, err := windowStore(hwnd)
	if err != nil {
		return "", "SHGetPropertyStoreForWindow", err
	}
	defer syscall.SyscallN(store.vtbl.release, uintptr(unsafe.Pointer(store)))
	for _, p := range []struct {
		pid   uint32
		name  string
		value string
	}{
		{pidRelaunchCmd, "PKEY_AppUserModel_RelaunchCommand", w.RelaunchCommand},
		{pidRelaunchName, "PKEY_AppUserModel_RelaunchDisplayNameResource", w.RelaunchDisplayName},
		{pidRelaunchIcon, "PKEY_AppUserModel_RelaunchIconResource", w.RelaunchIcon},
		{pidAppUserModelID, "PKEY_AppUserModel_ID", w.ID},
	} {
		if p.value == "" {
			continue
		}
		if err := store.set(p.pid, p.value); err != nil {
			return "", p.name, err
		}
	}
	if hr, _, _ := syscall.SyscallN(store.vtbl.done, uintptr(unsafe.Pointer(store))); int32(hr) < 0 {
		return "", "IPropertyStore.Commit", HRESULT(hr)
	}
	readback, err = store.get(pidAppUserModelID)
	if err != nil {
		return "", "read back PKEY_AppUserModel_ID", err
	}
	return readback, "", nil
}

// WindowID reads hwnd's PKEY_AppUserModel_ID; empty when it is not set.
func WindowID(hwnd uintptr) (string, error) {
	store, err := windowStore(hwnd)
	if err != nil {
		return "", err
	}
	defer syscall.SyscallN(store.vtbl.release, uintptr(unsafe.Pointer(store)))
	return store.get(pidAppUserModelID)
}

func windowStore(hwnd uintptr) (*propertyStore, error) {
	if err := procWindowPropertyStore.Find(); err != nil {
		return nil, err
	}
	var store *propertyStore
	hr, _, _ := procWindowPropertyStore.Call(hwnd, uintptr(unsafe.Pointer(&iidIPropertyStore)), uintptr(unsafe.Pointer(&store)))
	if int32(hr) < 0 {
		return nil, HRESULT(hr)
	}
	if store == nil {
		return nil, fmt.Errorf("SHGetPropertyStoreForWindow returned no store")
	}
	return store, nil
}

func (s *propertyStore) set(pid uint32, value string) error {
	text, err := windows.UTF16PtrFromString(value)
	if err != nil {
		return err
	}
	key := propertyKey{fmtid: fmtidAppUserModel, pid: pid}
	v := propVariant{vt: vtLPWSTR, text: text}
	hr, _, _ := syscall.SyscallN(s.vtbl.setValue, uintptr(unsafe.Pointer(s)), uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&v)))
	runtime.KeepAlive(text)
	if int32(hr) < 0 {
		return HRESULT(hr)
	}
	return nil
}

func (s *propertyStore) get(pid uint32) (string, error) {
	key := propertyKey{fmtid: fmtidAppUserModel, pid: pid}
	var v propVariant
	hr, _, _ := syscall.SyscallN(s.vtbl.getValue, uintptr(unsafe.Pointer(s)), uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&v)))
	if int32(hr) < 0 {
		return "", HRESULT(hr)
	}
	text := ""
	if v.vt == vtLPWSTR && v.text != nil {
		text = windows.UTF16PtrToString(v.text)
	}
	// The store allocated the value; PropVariantClear frees it.
	if procPropVariantClear.Find() == nil {
		procPropVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	}
	return text, nil
}
