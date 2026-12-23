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
	"strings"
	"unicode/utf16"
	"unsafe"
)

// TextKeyContext types one character, or presses Enter. A character on a US
// keyboard is a key down, its text and the key up, with Shift where that key
// needs it. Any other character, a tab and a line break are the text alone: no
// key is claimed for them. A line break is a carriage return; Blink ignores a
// typed LF. Only its keypress confirms a character: a key down or up says
// nothing about the text. Enter carries the keycode resolved from the live X
// server on the CEF UI thread.
func (h *Host) TextKeyContext(ctx context.Context, handle Handle, character rune, isEnter bool) error {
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
	if character < 0 || character > 0x10FFFF || character >= 0xD800 && character <= 0xDFFF {
		return errors.New("cef: invalid Unicode character")
	}
	return h.sendTextKey(ctx, handle, textKeyFor(character))
}

// textKey is one character to type: its key if a US keyboard has one, the
// events to send, and the event that confirms it.
type textKey struct {
	character rune
	units     []uint16
	key       usKey
	events    []int32
	spec      observedInputSpec
}

func textKeyFor(character rune) textKey {
	units := utf16.Encode([]rune{character})
	spec := observedInputSpec{unit: "key", kind: observeCharacters, first: int32(units[0])}
	if len(units) == 2 {
		spec.second = int32(units[1])
	}
	key, hasKey := usKeyFor(character)
	events := []int32{KeyChar}
	if hasKey {
		events = []int32{KeyRawKeyDown, KeyChar, KeyUp}
	}
	return textKey{character: character, units: units, key: key, events: events, spec: spec}
}

func (h *Host) sendTextKey(ctx context.Context, handle Handle, k textKey) error {
	return h.observeInput(ctx, handle, k.spec, func() error {
		if k.character < ' ' && k.character != '\t' && k.character != '\r' || k.character == 0x7F {
			return &inputDeliveryError{code: "native_key_refused", cause: "control_character_has_no_text"}
		}
		for i, event := range k.events {
			if C.shim_linux_text_event(C.int(handle), C.int(event), C.int(k.key.windows), C.int(k.key.modifiers), C.uint(k.key.dom),
				C.uint(k.character), (*C.ushort)(unsafe.Pointer(&k.units[0])), C.int(len(k.units))) == 0 {
				return h.refuseInputHost(ctx, handle, "key", i > 0)
			}
		}
		return nil
	})
}

// usKey is a key as a page sees it: Chromium's DOM code for its place on the
// keyboard, the Windows key code, and Shift when the character needs it.
type usKey struct {
	dom                uint32
	windows, modifiers int32
}

// The keys from DOM code 0x07001E on, in order: plain and shifted characters
// and their Windows key codes. A NUL is a key that types no text (Enter,
// Escape, Backspace, Tab) or a key US keyboards do not have.
const (
	usKeyPlain   = "1234567890\x00\x00\x00\x00 -=[]\\\x00;'`,./"
	usKeyShifted = "!@#$%^&*()\x00\x00\x00\x00\x00_+{}|\x00:\"~<>?"
	usKeyWindows = "1234567890\x00\x00\x00\x00 \xBD\xBB\xDB\xDD\xDC\x00\xBA\xDE\xC0\xBC\xBE\xBF"
)

func usKeyFor(character rune) (usKey, bool) {
	const shift = 1 << 1 // CEF_EVENTFLAG_SHIFT_DOWN
	switch {
	case character >= 'a' && character <= 'z':
		return usKey{dom: 0x070004 + uint32(character-'a'), windows: character - 'a' + 'A'}, true
	case character >= 'A' && character <= 'Z':
		return usKey{dom: 0x070004 + uint32(character-'A'), windows: character, modifiers: shift}, true
	case character < ' ' || character > '~':
		return usKey{}, false
	}
	if i := strings.IndexRune(usKeyPlain, character); i >= 0 {
		return usKey{dom: 0x07001E + uint32(i), windows: int32(usKeyWindows[i])}, true
	}
	i := strings.IndexRune(usKeyShifted, character)
	return usKey{dom: 0x07001E + uint32(i), windows: int32(usKeyWindows[i]), modifiers: shift}, i >= 0
}
