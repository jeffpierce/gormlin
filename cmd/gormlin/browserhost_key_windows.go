//go:build windows

package main

import (
	"context"
	"syscall"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// Key sends Windows native scan codes so DOM keyboard events retain key identity.
func (a *cefBrowserHost) Key(ctx context.Context, ev browsertools.KeyEvent) error {
	const shiftFlag = 1 << 1
	if ev.IsEnter {
		return a.keyStroke(ctx, 0x0D, 0, '\r')
	}
	r := ev.Character
	if r > 0xFFFF {
		h, l := utf16Surrogates(r)
		return a.host.KeySequenceContext(ctx, a.currentHandle(ctx), []cef.KeyInput{
			{EventType: cef.KeyChar, WindowsKeyCode: int32(h), Character: h, Unmodified: h},
			{EventType: cef.KeyChar, WindowsKeyCode: int32(l), Character: l, Unmodified: l},
		})
	}
	scanCode, _, _ := procVkKeyScanW.Call(uintptr(uint16(r)))
	vkAndShift := int16(uint16(scanCode))
	if vkAndShift == -1 {
		return a.host.KeyContext(ctx, a.currentHandle(ctx), cef.KeyChar, int32(r), 0, 0, uint16(r), uint16(r))
	}
	vk := int32(vkAndShift & 0xFF)
	var mods int32
	if vkAndShift&0x100 != 0 {
		mods = shiftFlag
	}
	return a.keyStroke(ctx, vk, mods, r)
}

func (a *cefBrowserHost) keyStroke(ctx context.Context, vk, mods int32, ch rune) error {
	scan, _, _ := procMapVirtualKeyW.Call(uintptr(vk), 0)
	nativeDown := int32(uint32(1) | uint32(scan)<<16)
	nativeUp := int32(uint32(1) | uint32(scan)<<16 | 1<<30 | 1<<31)
	return a.host.KeySequenceContext(ctx, a.currentHandle(ctx), []cef.KeyInput{
		{EventType: cef.KeyRawKeyDown, WindowsKeyCode: vk, NativeKeyCode: nativeDown, Modifiers: mods},
		{EventType: cef.KeyChar, WindowsKeyCode: int32(ch), NativeKeyCode: nativeDown, Modifiers: mods, Character: uint16(ch), Unmodified: uint16(ch)},
		{EventType: cef.KeyUp, WindowsKeyCode: vk, NativeKeyCode: nativeUp, Modifiers: mods},
	})
}

func utf16Surrogates(r rune) (hi, lo uint16) {
	v := uint32(r) - 0x10000
	return uint16(0xD800 + (v >> 10)), uint16(0xDC00 + (v & 0x3FF))
}

var (
	user32Keys         = syscall.NewLazyDLL("user32.dll")
	procVkKeyScanW     = user32Keys.NewProc("VkKeyScanW")
	procMapVirtualKeyW = user32Keys.NewProc("MapVirtualKeyW")
)
