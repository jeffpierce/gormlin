//go:build windows

package folderpicker

// COM and owned-window plumbing for the folder picker. The COM objects here are
// allocated by the shell, not by Go, and are held as unsafe.Pointer for their
// whole life, so no integer address is ever converted back into a pointer.
// Nothing in this file reads a file, creates a directory, or keeps state beyond
// one open dialog's owned-popup lookup.

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dialogSearch is one owned-popup lookup. The enumeration callback reaches it by
// integer id through activeSearches, never by casting the callback's lparam to a
// pointer: an lparam is an integer the OS handed back, and converting it to
// unsafe.Pointer is the misuse go vet's unsafeptr check rejects.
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
		// An id this process never registered, or one already released: stop
		// enumerating rather than reading an address the callback supplied.
		return 0
	}
	var processID uint32
	actualThread, _, _ := getWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&processID)))
	if uint32(actualThread) != search.threadID || processID != windows.GetCurrentProcessId() {
		return 1
	}
	windowOwner, _, _ := getWindow.Call(hwnd, gwOwner)
	if windowOwner == search.owner {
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

func validOwnedDialog(hwnd uintptr, threadID uint32, owner uintptr) bool {
	if hwnd == 0 || owner == 0 {
		return false
	}
	if ok, _, _ := isWindow.Call(hwnd); ok == 0 {
		return false
	}
	var processID uint32
	actualThread, _, _ := getWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&processID)))
	if uint32(actualThread) != threadID || processID != windows.GetCurrentProcessId() {
		return false
	}
	windowOwner, _, _ := getWindow.Call(hwnd, gwOwner)
	return windowOwner == owner
}

// comCall invokes one vtable slot of a shell-allocated COM object. The object and
// its vtable stay unsafe.Pointer throughout and the slot offset is taken with
// unsafe.Add, so pointer arithmetic never round-trips through a uintptr variable.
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

func hresultError(action string, hr uintptr) error {
	return fmt.Errorf("folder picker: %s failed (HRESULT 0x%08x)", action, uint32(hr))
}
