//go:build darwin

package cef

/*
#include "shim.h"
#include "shim_wheel.h"
*/
import "C"

import (
	"context"
	"errors"
	"unicode/utf16"
	"unsafe"
)

// TextKeyContext types one character, or presses Return, as one key down and
// up handed to Chromium's own key handler (shim_content_key_darwin.m). The
// error names the refusal; a refused stroke typed nothing.
func (h *Host) TextKeyContext(ctx context.Context, handle Handle, character rune, isEnter bool) error {
	if !isEnter && (character < 0 || character > 0x10FFFF || character >= 0xD800 && character <= 0xDFFF) {
		return errors.New("cef: invalid Unicode character")
	}
	var units []uint16
	if !isEnter {
		units = utf16.Encode([]rune{character})
	}
	spec := observedInputSpec{unit: "key", kind: observeStroke}
	if isEnter {
		spec.first = 13
	} else {
		spec.second = int32(units[0])
		if len(units) == 2 {
			spec.third = int32(units[1])
		}
	}
	return h.observeInput(ctx, handle, spec, func() error {
		var first *C.ushort
		if len(units) > 0 {
			first = (*C.ushort)(unsafe.Pointer(&units[0]))
		}
		enter := C.int(0)
		if isEnter {
			enter = 1
		}
		if refusal := C.shim_mac_content_key(C.int(handle), first, C.int(len(units)), enter); refusal != nil {
			return &inputDeliveryError{code: "native_key_refused", cause: C.GoString(refusal)}
		}
		return nil
	})
}
