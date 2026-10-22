//go:build darwin

package main

import (
	"context"
	"unicode/utf16"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// Key sends text through CEF's character path on macOS. The return key also
// carries a native key-down/up pair so pages can handle its key identity.
func (a *cefBrowserHost) Key(ctx context.Context, ev browsertools.KeyEvent) error {
	if ev.IsEnter {
		return a.host.KeySequenceContext(ctx, a.currentHandle(ctx), []cef.KeyInput{
			{EventType: cef.KeyRawKeyDown, WindowsKeyCode: 13, NativeKeyCode: 36},
			{EventType: cef.KeyChar, WindowsKeyCode: 13, NativeKeyCode: 36, Character: '\r', Unmodified: '\r'},
			{EventType: cef.KeyUp, WindowsKeyCode: 13, NativeKeyCode: 36},
		})
	}
	units := utf16.Encode([]rune{ev.Character})
	events := make([]cef.KeyInput, 0, len(units))
	for _, unit := range units {
		events = append(events, cef.KeyInput{EventType: cef.KeyChar, WindowsKeyCode: int32(unit), Character: unit, Unmodified: unit})
	}
	return a.host.KeySequenceContext(ctx, a.currentHandle(ctx), events)
}
