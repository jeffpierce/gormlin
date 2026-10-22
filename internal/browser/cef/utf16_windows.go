//go:build windows

package cef

// utf16_windows.go -- w5b-join-browser reconciliation helpers. The cef-host
// leaf coded this package against a stand-in header (cef_host_standin.h,
// deleted by the join) whose string parameters were UTF-8 `const char*`. The
// REAL shim.h landed by cef-shim takes UTF-16 `const unsigned short*` with
// explicit lengths everywhere ("Strings are UTF-16 buffers with explicit
// lengths; buffers only need to live for the duration of the call" --
// shim.h's package comment). These helpers are the one shared conversion
// point so bootstrap.go/host.go/events.go/pump.go do not each grow a copy.
//
// LIFETIME RULE at every call site: the []uint16 backing store must stay
// alive across the C call. The pointer argument alone does not root the
// slice for the GC, so call sites hold the slice in a local and follow the
// C call with runtime.KeepAlive(slice). The shim documents that it does not
// retain the buffer past the call, which is exactly what the cgo pointer
// passing rules require for passing a pointer to Go memory into C.

/*
#include "shim.h"
*/
import "C"

import (
	"unicode/utf16"
	"unsafe"
)

// utf16Units encodes s as UTF-16 code units with no terminator; the shim
// takes explicit lengths, never NUL-terminated buffers.
func utf16Units(s string) []uint16 {
	if s == "" {
		return nil
	}
	return utf16.Encode([]rune(s))
}

// u16ptr returns the shim-facing pointer for a utf16Units result, or nil for
// an empty string (the shim's shim_set_str treats NULL/0 as an empty
// cef_string_t). The caller keeps u alive across the C call; see the file
// comment.
func u16ptr(u []uint16) *C.ushort {
	if len(u) == 0 {
		return nil
	}
	return (*C.ushort)(unsafe.Pointer(&u[0]))
}

// decodeUTF16 converts a shim event string (goCefEvent's str/len pair) back
// into a Go string. A nil/empty buffer decodes to "".
func decodeUTF16(str *C.ushort, length C.int) string {
	if str == nil || length <= 0 {
		return ""
	}
	units := unsafe.Slice((*uint16)(unsafe.Pointer(str)), int(length))
	return string(utf16.Decode(units))
}
