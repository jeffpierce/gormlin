//go:build windows && cgo

package computeruse

// native_windows_winmgmt.go is the Go side of native_win_winmgmt.c, split from
// native_windows.go for the 300-line bound.

/*
#include <windows.h>
#include <stdlib.h>
#include "native_win.h"
*/
import "C"

// nativeWindowAction performs one window_* change and returns the window as
// read back; FinishWindowAction judges it against the request.
func nativeWindowAction(req Request) Response {
	id, freeID := nativeCString(req.WindowID)
	defer freeID()
	action, freeAction := nativeCString(req.Action)
	defer freeAction()
	var after C.CUWindow
	var possible C.int
	cause := make([]C.char, 256)
	if C.cu_window_manage(id, action, C.int(req.X), C.int(req.Y), C.int(req.Width), C.int(req.Height), &after, &possible, &cause[0], C.size_t(len(cause))) == 0 {
		return Response{Cause: goString(&cause[0], "window_action_failed"), EffectPossible: possible != 0}
	}
	w := windowFromC(&after)
	return Response{OK: true, EffectPossible: true, Window: &w, Truncated: after.text_truncated != 0}
}
