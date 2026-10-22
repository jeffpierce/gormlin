//go:build windows

package browser

import (
	"fmt"
	"syscall"
	"unsafe"
)

// point mirrors the Win32 POINT struct for GetCursorPos.
type point struct{ X, Y int32 }

var procGetCursorPos = syscall.NewLazyDLL("user32.dll").NewProc("GetCursorPos")

func getCursorPos() (x, y int, err error) {
	var pt point
	r1, _, callErr := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if r1 == 0 {
		return 0, 0, fmt.Errorf("GetCursorPos failed: %w", callErr)
	}
	return int(pt.X), int(pt.Y), nil
}
