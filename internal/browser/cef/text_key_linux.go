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
	if isEnter {
		spec := observedInputSpec{unit: "key", kind: observeStroke, first: 13}
		return h.observeInput(ctx, handle, spec, func() error {
			keycode := C.shim_linux_return_keycode()
			if keycode == 0 {
				return &inputDeliveryError{code: "native_key_refused", cause: "x_server_enter_keycode_unavailable"}
			}
			return h.sendKeySequence(ctx, handle, []KeyInput{
				{EventType: KeyRawKeyDown, WindowsKeyCode: 13, NativeKeyCode: int32(keycode)},
				{EventType: KeyChar, WindowsKeyCode: 13, NativeKeyCode: int32(keycode), Character: '\r', Unmodified: '\r'},
				{EventType: KeyUp, WindowsKeyCode: 13, NativeKeyCode: int32(keycode)},
			})
		})
	}
	sequence := make([]KeyInput, 0, len(units))
	for _, unit := range units {
		sequence = append(sequence, KeyInput{EventType: KeyChar, WindowsKeyCode: int32(unit), Character: unit, Unmodified: unit})
	}
	return h.KeySequenceContext(ctx, handle, sequence)
}
