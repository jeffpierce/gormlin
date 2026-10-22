//go:build windows

package nativeui

// COM and window plumbing for the file dialog. The COM objects here are
// allocated by the shell, not by Go, and are held as unsafe.Pointer so no
// integer address is ever converted back into a pointer. Nothing in this file
// reads a file, launches anything, or keeps state beyond one open dialog.

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

const (
	clsctxInprocServer = 1
	wmClose            = 0x0010
	gwOwner            = 4
	modalPollInterval  = 25 * time.Millisecond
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

// validOwner requires a live window of this process: an unowned modal dialog is
// refused rather than opened.
func validOwner(owner uintptr) bool {
	if owner == 0 {
		return false
	}
	if live, _, _ := isWindow.Call(owner); live == 0 {
		return false
	}
	var processID uint32
	thread, _, _ := getWindowThreadPID.Call(owner, uintptr(unsafe.Pointer(&processID)))
	return thread != 0 && processID == windows.GetCurrentProcessId()
}

func createDialog() (unsafe.Pointer, error) {
	var dialog unsafe.Pointer
	hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&fileOpenDialogCLSID)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&fileOpenDialogIID)), uintptr(unsafe.Pointer(&dialog)))
	if failed(hr) {
		return nil, hresultRefusal("create dialog", hr)
	}
	return dialog, nil
}

func createShellItem(path string) (unsafe.Pointer, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, pickError("create folder item", seam.RefusalInternalError, err)
	}
	var item unsafe.Pointer
	hr, _, _ := shCreateItem.Call(uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&shellItemIID)), uintptr(unsafe.Pointer(&item)))
	if failed(hr) {
		return nil, hresultRefusal("create folder item", hr)
	}
	return item, nil
}

// comdlgFilterSpec is COMDLG_FILTERSPEC: a display name and its pattern.
type comdlgFilterSpec struct {
	Name *uint16
	Spec *uint16
}

func setFileTypes(dialog unsafe.Pointer, filters []filterSpec) error {
	if len(filters) == 0 {
		return nil
	}
	specs := make([]comdlgFilterSpec, 0, len(filters))
	for _, filter := range filters {
		name, err := windows.UTF16PtrFromString(filter.Name)
		if err != nil {
			return pickError("set file types", seam.RefusalInternalError, err)
		}
		pattern, err := windows.UTF16PtrFromString(filter.Spec)
		if err != nil {
			return pickError("set file types", seam.RefusalInternalError, err)
		}
		specs = append(specs, comdlgFilterSpec{Name: name, Spec: pattern})
	}
	hr := comCall(dialog, 4, uintptr(len(specs)), uintptr(unsafe.Pointer(&specs[0])))
	keepFilterSpecsAlive(specs)
	if failed(hr) {
		return hresultRefusal("set file types", hr)
	}
	return nil
}

// keepFilterSpecsAlive holds the filter strings until the shell has copied them.
func keepFilterSpecsAlive(specs []comdlgFilterSpec) {
	for i := range specs {
		runtime.KeepAlive(specs[i].Name)
		runtime.KeepAlive(specs[i].Spec)
	}
	runtime.KeepAlive(specs)
}

func setTitle(dialog unsafe.Pointer, title string) error {
	text, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return pickError("set title", seam.RefusalInternalError, err)
	}
	hr := comCall(dialog, 17, uintptr(unsafe.Pointer(text)))
	if failed(hr) {
		return hresultRefusal("set title", hr)
	}
	return nil
}

// displayName reads the selected item's filesystem path and frees the shell's
// buffer. Only the decoded string leaves this function.
func displayName(item unsafe.Pointer) (string, error) {
	var raw *uint16
	if hr := comCall(item, 5, sigdnFilePath, uintptr(unsafe.Pointer(&raw))); failed(hr) {
		return "", hresultRefusal("read selected path", hr)
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(raw))
	return windows.UTF16PtrToString(raw), nil
}

// runModal shows the dialog owned by owner and keeps a watcher alive for the
// duration, so a cancelled context closes that exact owned modal window instead
// of leaving the operator with a dialog nobody is waiting on.
func runModal(ctx context.Context, dialog unsafe.Pointer, owner uintptr) (uintptr, error) {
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
	return hr, nil
}

func closeOnCancel(ctx context.Context, owner uintptr, threadID uint32, done <-chan struct{}) {
	ticker := time.NewTicker(modalPollInterval)
	defer ticker.Stop()
	cancel := ctx.Done()
	cancelled, closeSent := false, false
	for {
		select {
		case <-done:
			return
		default:
		}
		if live, _, _ := isWindow.Call(owner); live == 0 {
			cancelled = true
		}
		if cancelled && !closeSent {
			if popup := findOwnedDialog(threadID, owner); ownedDialog(popup, threadID, owner) {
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
			cancelled, cancel = true, nil
		case <-ticker.C:
		}
	}
}

// dialogSearch is one owned-popup lookup. It is reached from the enumeration
// callback by integer id, never by casting the callback's lparam to a pointer.
type dialogSearch struct {
	threadID uint32
	owner    uintptr
	found    uintptr
}

var (
	searchMu       sync.Mutex
	searchSequence uintptr
	activeSearches = map[uintptr]*dialogSearch{}
)

func registerSearch(search *dialogSearch) uintptr {
	searchMu.Lock()
	defer searchMu.Unlock()
	searchSequence++
	id := searchSequence
	activeSearches[id] = search
	return id
}

func lookupSearch(id uintptr) *dialogSearch {
	searchMu.Lock()
	defer searchMu.Unlock()
	return activeSearches[id]
}

func releaseSearch(id uintptr) {
	searchMu.Lock()
	defer searchMu.Unlock()
	delete(activeSearches, id)
}

var enumDialogCallback = syscall.NewCallback(func(hwnd, lparam uintptr) uintptr {
	search := lookupSearch(lparam)
	if search == nil {
		return 0
	}
	var processID uint32
	thread, _, _ := getWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&processID)))
	if uint32(thread) != search.threadID || processID != windows.GetCurrentProcessId() {
		return 1
	}
	if windowOwner, _, _ := getWindow.Call(hwnd, gwOwner); windowOwner == search.owner {
		search.found = hwnd
		return 0
	}
	return 1
})

func findOwnedDialog(threadID uint32, owner uintptr) uintptr {
	search := &dialogSearch{threadID: threadID, owner: owner}
	id := registerSearch(search)
	defer releaseSearch(id)
	_, _, _ = enumThreadWindows.Call(uintptr(threadID), enumDialogCallback, id)
	return search.found
}

func ownedDialog(hwnd uintptr, threadID uint32, owner uintptr) bool {
	if hwnd == 0 || owner == 0 {
		return false
	}
	if live, _, _ := isWindow.Call(hwnd); live == 0 {
		return false
	}
	var processID uint32
	thread, _, _ := getWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&processID)))
	if uint32(thread) != threadID || processID != windows.GetCurrentProcessId() {
		return false
	}
	windowOwner, _, _ := getWindow.Call(hwnd, gwOwner)
	return windowOwner == owner
}

// comCall invokes one vtable slot of a shell-allocated COM object.
func comCall(object unsafe.Pointer, index uintptr, args ...uintptr) uintptr {
	vtable := *(*unsafe.Pointer)(object)
	address := *(*uintptr)(unsafe.Add(vtable, index*unsafe.Sizeof(uintptr(0))))
	callArgs := make([]uintptr, 1, len(args)+1)
	callArgs[0] = uintptr(object)
	callArgs = append(callArgs, args...)
	result, _, _ := syscall.SyscallN(address, callArgs...)
	return result
}

func release(object unsafe.Pointer) {
	if object != nil {
		_ = comCall(object, 2)
	}
}

func failed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

// hresultRefusal keeps the platform code in the wrapped error for the host log
// and reports one closed cause to the surface.
func hresultRefusal(op string, hr uintptr) error {
	return pickError(op, seam.RefusalDependencyUnavailable,
		fmt.Errorf("HRESULT 0x%08x", uint32(hr)))
}
