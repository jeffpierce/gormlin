//go:build ceftrustedinput && windows

package cef

import "context"

// injectProbeKey types "a" with the Win32 key identity the product sends
// (cmd/gormlin/browserhost_key_windows.go keyStroke): scan code 0x1E.
func injectProbeKey(ctx context.Context, h *Host, handle Handle) error {
	const vk, ch = 0x41, 'a'
	down := int32(1 | 0x1E<<16)
	upBits := uint32(1 | 0x1E<<16 | 1<<30 | 1<<31)
	up := int32(upBits)
	return h.KeySequenceContext(ctx, handle, []KeyInput{
		{EventType: KeyRawKeyDown, WindowsKeyCode: vk, NativeKeyCode: down},
		{EventType: KeyChar, WindowsKeyCode: ch, NativeKeyCode: down, Character: ch, Unmodified: ch},
		{EventType: KeyUp, WindowsKeyCode: vk, NativeKeyCode: up},
	})
}
