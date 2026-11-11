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
	"fmt"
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
	return h.DoContentContext(ctx, func() error {
		if err := h.refuseRendererGone(handle, "text_key"); err != nil {
			return err
		}
		if err := checkNativeInput(ctx, handle); err != nil {
			return err
		}
		var first *C.ushort
		if len(units) > 0 {
			first = (*C.ushort)(unsafe.Pointer(&units[0]))
		}
		enter := C.int(0)
		if isEnter {
			enter = 1
		}
		if refusal := C.shim_mac_content_key(C.int(handle), first, C.int(len(units)), enter); refusal != nil {
			return fmt.Errorf("cef: macOS did not take the key: %s", C.GoString(refusal))
		}
		return nil
	})
}
