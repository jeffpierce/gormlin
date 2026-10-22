//go:build windows

package folderpicker

import (
	"context"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	clsctxInprocServer = 1
	fosNoChangedir     = 0x00000008
	fosForceFileSystem = 0x00000040
	fosPathMustExist   = 0x00000800
	fosPickFolders     = 0x00000020
	sigdnFilePath      = 0x80058000
	hresultCancelled   = 0x800704C7
	wmClose            = 0x0010
	gwOwner            = 4
)

var (
	fileOpenDialogCLSID = mustGUID("DC1C5A9C-E88A-4DDE-A5A1-60F82A20AEF7")
	fileOpenDialogIID   = mustGUID("D57C7288-D4AD-4768-BE02-9D969532D960")
	shellItemIID        = mustGUID("43826D1E-E718-42EE-BC55-A1E261C37BFE")
	coCreateInstance    = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	shCreateItem        = windows.NewLazySystemDLL("shell32.dll").NewProc("SHCreateItemFromParsingName")
	enumThreadWindows   = windows.NewLazySystemDLL("user32.dll").NewProc("EnumThreadWindows")
	getWindow           = windows.NewLazySystemDLL("user32.dll").NewProc("GetWindow")
	getWindowThreadPID  = windows.NewLazySystemDLL("user32.dll").NewProc("GetWindowThreadProcessId")
	isWindow            = windows.NewLazySystemDLL("user32.dll").NewProc("IsWindow")
	postMessage         = windows.NewLazySystemDLL("user32.dll").NewProc("PostMessageW")
)

func mustGUID(value string) windows.GUID {
	guid, err := windows.GUIDFromString("{" + value + "}")
	if err != nil {
		panic(err)
	}
	return guid
}

// Choose runs the COM dialog on a locked STA thread and keeps it owned by the
// supplied Gormlin HWND. Context cancellation posts WM_CLOSE to that owned
// modal window; no directory is created, moved, or selected optimistically.
func Choose(ctx context.Context, owner uintptr, initial string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", true, err
	}
	if owner == 0 {
		return "", false, ErrInvalidOwner
	}
	if ok, _, _ := isWindow.Call(owner); ok == 0 {
		return "", false, ErrInvalidOwner
	}
	var ownerPID uint32
	if thread, _, _ := getWindowThreadPID.Call(owner, uintptr(unsafe.Pointer(&ownerPID))); thread == 0 || ownerPID != windows.GetCurrentProcessId() {
		return "", false, ErrInvalidOwner
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		return "", false, fmt.Errorf("folder picker: initialize COM: %w", err)
	}
	defer windows.CoUninitialize()

	path, cancelled, err := show(ctx, owner, initial)
	return path, cancelled, err
}

func show(ctx context.Context, owner uintptr, initial string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", true, err
	}
	dialog, err := createDialog()
	if err != nil {
		return "", false, err
	}
	defer release(dialog)
	// The shell owns these COM objects. They are held as unsafe.Pointer for their
	// whole life so no integer address is ever converted back into a pointer.
	var options uint32
	if hr := comCall(dialog, 10, uintptr(unsafe.Pointer(&options))); failed(hr) {
		return "", false, hresultError("read picker options", hr)
	}
	options |= fosPickFolders | fosForceFileSystem | fosPathMustExist | fosNoChangedir
	if hr := comCall(dialog, 9, uintptr(options)); failed(hr) {
		return "", false, hresultError("set picker options", hr)
	}
	if validateInitial(initial) {
		item, itemErr := createShellItem(initial)
		if itemErr == nil {
			defer release(item)
			if hr := comCall(dialog, 12, uintptr(item)); failed(hr) {
				return "", false, hresultError("set picker folder", hr)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return "", true, err
	}
	done := make(chan struct{})
	watcherDone := make(chan struct{})
	threadID := windows.GetCurrentThreadId()
	go func() {
		defer close(watcherDone)
		closeOnCancel(ctx, owner, threadID, done)
	}()
	hr := comCall(dialog, 3, owner)
	close(done)
	<-watcherDone
	if uint32(hr) == hresultCancelled {
		return "", true, nil
	}
	if failed(hr) {
		return "", false, hresultError("show picker", hr)
	}
	var result unsafe.Pointer
	if hr = comCall(dialog, 20, uintptr(unsafe.Pointer(&result))); failed(hr) {
		return "", false, hresultError("read picker result", hr)
	}
	defer release(result)
	var rawPath *uint16
	if hr = comCall(result, 5, sigdnFilePath, uintptr(unsafe.Pointer(&rawPath))); failed(hr) {
		return "", false, hresultError("read selected path", hr)
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(rawPath))
	path, err := validateSelection(windows.UTF16PtrToString(rawPath))
	return path, false, err
}

func createDialog() (unsafe.Pointer, error) {
	var dialog unsafe.Pointer
	hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&fileOpenDialogCLSID)), 0, clsctxInprocServer, uintptr(unsafe.Pointer(&fileOpenDialogIID)), uintptr(unsafe.Pointer(&dialog)))
	if failed(hr) {
		return nil, hresultError("create picker", hr)
	}
	return dialog, nil
}

func createShellItem(path string) (unsafe.Pointer, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	var item unsafe.Pointer
	hr, _, _ := shCreateItem.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&shellItemIID)), uintptr(unsafe.Pointer(&item)))
	if failed(hr) {
		return nil, hresultError("create initial folder", hr)
	}
	return item, nil
}

func closeOnCancel(ctx context.Context, owner uintptr, threadID uint32, done <-chan struct{}) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	cancel := ctx.Done()
	cancelRequested := false
	closeSent := false
	for {
		select {
		case <-done:
			return
		default:
		}
		cancelled := cancelRequested
		if ok, _, _ := isWindow.Call(owner); ok == 0 {
			cancelled = true
		}
		if cancelled && !closeSent {
			select {
			case <-done:
				return
			default:
			}
			popup := findOwnedDialog(threadID, owner)
			if validOwnedDialog(popup, threadID, owner) {
				select {
				case <-done:
					return
				default:
				}
				_, _, _ = postMessage.Call(popup, wmClose, 0, 0)
				closeSent = true
			}
		}
		select {
		case <-done:
			return
		case <-cancel:
			cancelRequested = true
			cancel = nil
		case <-ticker.C:
		}
	}
}
