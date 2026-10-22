//go:build windows && cgo

package computeruse

/*
#define COBJMACROS
#include <windows.h>
#include <uiautomationclient.h>
#include <stdlib.h>
#include "native_win.h"
*/
import "C"

import (
	"strings"
	"unsafe"
)

func nativeReleaseInput(req Request) Response {
	if strings.IndexByte(req.ReleaseAction, 0) >= 0 || strings.IndexByte(req.Key, 0) >= 0 || strings.IndexByte(req.Button, 0) >= 0 {
		return Response{Cause: "cleanup_input_unconfirmed"}
	}
	wtext, textCause := nativeWideText(req.Text)
	if textCause != "" {
		return Response{Cause: "cleanup_input_unconfirmed"}
	}
	var text *C.wchar_t
	if len(wtext) > 0 {
		text = (*C.wchar_t)(unsafe.Pointer(&wtext[0]))
	}
	action, freeAction := nativeCString(req.ReleaseAction)
	defer freeAction()
	key, freeKey := nativeCString(req.Key)
	defer freeKey()
	button, freeButton := nativeCString(req.Button)
	defer freeButton()
	cause := make([]C.char, 256)
	if C.cu_release_input(action, key, button, text, &cause[0], C.size_t(len(cause))) == 0 {
		return Response{Cause: goString(&cause[0], "cleanup_input_unconfirmed")}
	}
	return Response{OK: true}
}
