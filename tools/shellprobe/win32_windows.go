//go:build windows

package main

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

var user32 = syscall.NewLazyDLL("user32.dll")
var enumWindows = user32.NewProc("EnumWindows")
var enumChildWindows = user32.NewProc("EnumChildWindows")
var getPID = user32.NewProc("GetWindowThreadProcessId")
var getClass = user32.NewProc("GetClassNameW")
var getRect = user32.NewProc("GetWindowRect")
var getClient = user32.NewProc("GetClientRect")
var clientToScreen = user32.NewProc("ClientToScreen")
var isVisible = user32.NewProc("IsWindowVisible")
var isIconic = user32.NewProc("IsIconic")
var isZoomed = user32.NewProc("IsZoomed")
var isWindow = user32.NewProc("IsWindow")
var sendTimeout = user32.NewProc("SendMessageTimeoutW")
var postMessage = user32.NewProc("PostMessageW")

type rect struct{ Left, Top, Right, Bottom int32 }
type point struct{ X, Y int32 }
type windowState struct {
	HWND           string         `json:"hwnd"`
	PID            uint32         `json:"pid"`
	ThreadID       uint32         `json:"thread_id"`
	Class          string         `json:"class"`
	Exists         bool           `json:"exists"`
	Visible        bool           `json:"visible"`
	Iconic         bool           `json:"iconic"`
	Zoomed         bool           `json:"zoomed"`
	WindowRect     rect           `json:"window_rect"`
	ClientRect     rect           `json:"client_rect"`
	ClientOrigin   point          `json:"client_origin_screen"`
	GeometryErrors []string       `json:"geometry_errors,omitempty"`
	NullProbe      *nullResult    `json:"wm_null,omitempty"`
	GUIThread      guiThreadState `json:"gui_thread"`
}
type nullResult struct {
	Delivered bool    `json:"delivered"`
	ElapsedMS int64   `json:"elapsed_ms"`
	Result    uintptr `json:"result"`
	Error     string  `json:"error,omitempty"`
}

func identity(hwnd uintptr) (uint32, uint32, string) {
	var pid uint32
	tid, _, _ := getPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	buf := make([]uint16, 256)
	n, _, _ := getClass.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return pid, uint32(tid), syscall.UTF16ToString(buf[:n])
}

func enumerate(parent uintptr) ([]uintptr, error) {
	var handles []uintptr
	cb := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		handles = append(handles, hwnd)
		return 1
	})
	// EnumChildWindows does not use its return value to report success.
	if parent != 0 {
		enumChildWindows.Call(parent, cb, 0)
		return handles, nil
	}
	ok, _, err := enumWindows.Call(cb, 0)
	if ok == 0 {
		return handles, fmt.Errorf("EnumWindows: %v", err)
	}
	return handles, nil
}

func findShell(pid uint32) (uintptr, error) {
	handles, err := enumerate(0)
	if err != nil {
		return 0, err
	}
	for _, h := range handles {
		p, _, class := identity(h)
		if p == pid && class == "GormlinShellWnd" {
			return h, nil
		}
	}
	return 0, nil
}

func truth(proc *syscall.LazyProc, hwnd uintptr) bool {
	v, _, _ := proc.Call(hwnd)
	return v != 0
}

func inspect(hwnd uintptr, probe bool) windowState {
	p, tid, class := identity(hwnd)
	s := windowState{HWND: fmt.Sprintf("0x%x", hwnd), PID: p, ThreadID: tid, Class: class,
		Exists: truth(isWindow, hwnd), Visible: truth(isVisible, hwnd),
		Iconic: truth(isIconic, hwnd), Zoomed: truth(isZoomed, hwnd)}
	s.GUIThread = readGUIThread(tid)
	for _, call := range []struct {
		name string
		proc *syscall.LazyProc
		ptr  unsafe.Pointer
	}{
		{"GetWindowRect", getRect, unsafe.Pointer(&s.WindowRect)},
		{"GetClientRect", getClient, unsafe.Pointer(&s.ClientRect)},
		{"ClientToScreen", clientToScreen, unsafe.Pointer(&s.ClientOrigin)},
	} {
		ok, _, err := call.proc.Call(hwnd, uintptr(call.ptr))
		if ok == 0 {
			s.GeometryErrors = append(s.GeometryErrors, fmt.Sprintf("%s: %v", call.name, err))
		}
	}
	if probe {
		r := probeNull(hwnd)
		s.NullProbe = &r
	}
	return s
}

func probeNull(hwnd uintptr) nullResult {
	var result uintptr
	start := time.Now()
	// SMTO_BLOCK | SMTO_ABORTIFHUNG. WM_NULL is a bounded pump probe,
	// not proof that mouse/focus/rendering/browser operations are healthy.
	ok, _, err := sendTimeout.Call(hwnd, 0, 0, 0, 3, 750, uintptr(unsafe.Pointer(&result)))
	r := nullResult{Delivered: ok != 0, ElapsedMS: time.Since(start).Milliseconds(), Result: result}
	if ok == 0 {
		r.Error = fmt.Sprintf("SendMessageTimeoutW returned zero: %v", err)
	}
	return r
}

func post(hwnd, msg, value uintptr) error {
	ok, _, err := postMessage.Call(hwnd, msg, value, 0)
	if ok == 0 {
		return fmt.Errorf("PostMessageW: %v", err)
	}
	return nil
}
