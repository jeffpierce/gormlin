package main

// headless_input.go -- keyboard input for the headless browser. The visible
// browser maps keys through each platform's native scan codes; an offscreen
// browser has no keyboard layout to consult, so printable ASCII is sent as a
// virtual-key stroke (keydown, char, keyup, like a real key press) and any
// other character as a char event, which inserts text without key identity.

import (
	"context"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

const virtualKeyReturn = 0x0D

func (s *headlessSurface) Key(ctx context.Context, ev browsertools.KeyEvent) error {
	if err := s.alive(); err != nil {
		return err
	}
	if ev.IsEnter {
		return s.stroke(ctx, virtualKeyReturn, '\r')
	}
	r := ev.Character
	switch {
	case r >= 'a' && r <= 'z':
		return s.stroke(ctx, int32(r-'a'+'A'), uint16(r))
	case r >= 'A' && r <= 'Z':
		return s.session.Keys(ctx, []cef.KeyInput{
			{EventType: cef.KeyRawKeyDown, WindowsKeyCode: int32(r), Modifiers: keyShift},
			{EventType: cef.KeyChar, WindowsKeyCode: int32(r), Modifiers: keyShift, Character: uint16(r), Unmodified: uint16(r)},
			{EventType: cef.KeyUp, WindowsKeyCode: int32(r), Modifiers: keyShift},
		})
	case r >= '0' && r <= '9', r == ' ':
		return s.stroke(ctx, int32(r), uint16(r))
	}
	var events []cef.KeyInput
	for _, unit := range utf16.Encode([]rune{r}) {
		events = append(events, cef.KeyInput{EventType: cef.KeyChar, WindowsKeyCode: int32(unit), Character: unit, Unmodified: unit})
	}
	return s.session.Keys(ctx, events)
}

// keyShift is CEF's EVENTFLAG_SHIFT_DOWN.
const keyShift = 1 << 1

func (s *headlessSurface) stroke(ctx context.Context, virtualKey int32, char uint16) error {
	return s.session.Keys(ctx, []cef.KeyInput{
		{EventType: cef.KeyRawKeyDown, WindowsKeyCode: virtualKey},
		{EventType: cef.KeyChar, WindowsKeyCode: int32(char), Character: char, Unmodified: char},
		{EventType: cef.KeyUp, WindowsKeyCode: virtualKey},
	})
}
