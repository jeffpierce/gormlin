//go:build windows || darwin || linux

package cef

// input_events.go -- host-injected mouse and keyboard commands
// (cef_browser_host_t->send_*_event; no CDP, no SendInput, no DOM
// dispatchEvent -- ADR-0003/ADR-0004). Split out of events.go by the
// renderer-crash change to keep both files inside the 300-line house limit.
//
// Every command here reaches the page's renderer process, so each one refuses
// typed while that renderer is gone (crash.go): injecting a click into a dead
// renderer produces no effect and no error, which is exactly the silent
// outcome the crash-handling delta exists to remove.

/*
#include "shim.h"
*/
import "C"

// MouseMove sends a host-injected mouse move at (x, y) in handle's
// coordinate space (D6: host-injected, isTrusted).
func (h *Host) MouseMove(handle Handle, x, y, modifiers int32) error {
	if err := h.refuseRendererGone(handle, "mouse_move"); err != nil {
		return err
	}
	return h.DoContent(func() error {
		C.shim_mouse_move(C.int(handle), C.int(x), C.int(y), C.int(modifiers))
		return nil
	})
}

// MouseClick sends a host-injected mouse button event. button is a
// SHIM_MOUSE_* value (0=left).
func (h *Host) MouseClick(handle Handle, x, y, button int32, up bool, clickCount, modifiers int32) error {
	if err := h.refuseRendererGone(handle, "mouse_click"); err != nil {
		return err
	}
	return h.DoContent(func() error {
		upInt := 0
		if up {
			upInt = 1
		}
		C.shim_mouse_click(C.int(handle), C.int(x), C.int(y), C.int(button), C.int(upInt), C.int(clickCount), C.int(modifiers))
		return nil
	})
}

// MouseWheel sends a host-injected wheel event. The landed shim takes no
// modifiers parameter (join reconciliation: the stand-in had one). A refused
// macOS wheel returns the named wheel error (wheel_dispatch.go).
func (h *Host) MouseWheel(handle Handle, x, y, deltaX, deltaY int32) error {
	if err := h.refuseRendererGone(handle, "mouse_wheel"); err != nil {
		return err
	}
	return h.DoContent(func() error {
		return h.dispatchMouseWheel(handle, x, y, deltaX, deltaY, nil)
	})
}

// Key event types, mirroring shim.h's SHIM_KEY_* (which mirror CEF 1:1).
const (
	KeyRawKeyDown int32 = 0
	KeyDown       int32 = 1
	KeyUp         int32 = 2
	KeyChar       int32 = 3
)

// Key sends a host-injected keyboard event with the landed shim's full
// 7-parameter surface: character/unmodifiedCharacter are UTF-16 code units
// used by SHIM_KEY_CHAR, and nativeKeyCode must already carry the Win32
// WM_KEYDOWN/WM_KEYUP lParam layout (scan code in bits 16-23; bits 30/31 set
// for KEYUP) so the page's e.code has a chance to populate (D8) -- the shim
// passes it through untouched (shim_input.c).
func (h *Host) Key(handle Handle, eventType, windowsKeyCode, nativeKeyCode, modifiers int32, character, unmodifiedCharacter uint16) error {
	if err := h.refuseRendererGone(handle, "key"); err != nil {
		return err
	}
	return h.DoContent(func() error {
		C.shim_key_event(C.int(handle), C.int(eventType), C.int(windowsKeyCode),
			C.int(nativeKeyCode), C.int(modifiers), C.ushort(character), C.ushort(unmodifiedCharacter))
		return nil
	})
}
