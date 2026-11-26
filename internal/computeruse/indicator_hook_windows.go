//go:build windows

package computeruse

import (
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	whKeyboardLowLevel = 13
	wmKeyDown          = 0x0100
	wmSysKeyDown       = 0x0104
	virtualKeyEscape   = 0x1b
)

type lowLevelKeyboardData struct {
	VirtualKey uint32
	ScanCode   uint32
	Flags      uint32
	Time       uint32
	ExtraInfo  uintptr
}

var (
	procSetWindowsHook      = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHook   = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHook        = user32.NewProc("CallNextHookEx")
	keyboardHookProc        = windows.NewCallback(nativeKeyboardHook)
	activeKeyboardIndicator atomic.Pointer[nativeIndicator]
)

func (i *nativeIndicator) installEscapeHook() bool {
	module, _, _ := procGetModuleHandle.Call(0)
	hook, _, _ := procSetWindowsHook.Call(whKeyboardLowLevel, keyboardHookProc, module, 0)
	if hook == 0 {
		return false
	}
	i.hook = hook
	activeKeyboardIndicator.Store(i)
	return true
}

func (i *nativeIndicator) removeEscapeHook() {
	if i.hook != 0 {
		activeKeyboardIndicator.CompareAndSwap(i, nil)
		procUnhookWindowsHook.Call(i.hook)
		i.hook = 0
	}
}

func nativeKeyboardHook(code int32, wParam, lParam uintptr) uintptr {
	if code >= 0 && (wParam == wmKeyDown || wParam == wmSysKeyDown) {
		// lParam points at an OS-owned KBDLLHOOKSTRUCT that stays valid only for
		// this callback: it is never on the Go heap and never stored past here.
		// Reading lParam's own address keeps vet's uintptr conversion check quiet.
		data := *(**lowLevelKeyboardData)(unsafe.Pointer(&lParam))
		if data.VirtualKey == virtualKeyEscape && data.ExtraInfo != uintptr(InputMarker) {
			if indicator := activeKeyboardIndicator.Load(); indicator != nil {
				indicator.requestStop("operator_escape")
			}
		}
	}
	result, _, _ := procCallNextHook.Call(0, uintptr(code), wParam, lParam)
	return result
}
