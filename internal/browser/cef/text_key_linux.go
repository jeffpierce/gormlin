//go:build linux

package cef

/*
#include "shim.h"
#include "shim_linux_private.h"
*/
import "C"

import (
	"context"
	"errors"
	"unicode/utf16"
)

// TextKeyContext sends text through CEF's native character path. Enter also
// carries the keycode resolved from the live X server on the CEF UI thread.
// Unicode text events preserve the typed UTF-16 units; they do not claim a
// physical keyboard code for every character/layout.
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
		if isEnter {
			keycode := C.shim_linux_return_keycode()
			if keycode == 0 {
				return errors.New("cef: X server Enter keycode unavailable")
			}
			for _, event := range []KeyInput{
				{EventType: KeyRawKeyDown, WindowsKeyCode: 13, NativeKeyCode: int32(keycode)},
				{EventType: KeyChar, WindowsKeyCode: 13, NativeKeyCode: int32(keycode), Character: '\r', Unmodified: '\r'},
				{EventType: KeyUp, WindowsKeyCode: 13, NativeKeyCode: int32(keycode)},
			} {
				C.shim_key_event(C.int(handle), C.int(event.EventType), C.int(event.WindowsKeyCode), C.int(event.NativeKeyCode), 0, C.ushort(event.Character), C.ushort(event.Unmodified))
			}
			return nil
		}
		for _, unit := range units {
			C.shim_key_event(C.int(handle), C.int(KeyChar), C.int(unit), 0, 0, C.ushort(unit), C.ushort(unit))
		}
		return nil
	})
}
