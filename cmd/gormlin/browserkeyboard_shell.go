package main

import (
	"runtime"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// routeShellKeyboard handles a browser chord the native key handler caught
// while the shell's own view (tab strip, blank tab-bar area, address bar,
// toolbar, side panels) held focus, not a page. The shell handle is never the
// active tab's handle, so before this the chord was dropped with no receipt.
// While the Browser panel is on screen the chord belongs to the active tab, so
// it is routed as if the page had it; elsewhere (Chat composer, Board) it is
// not a browser shortcut and the drop is logged with its cause.
func (b *browserWiring) routeShellKeyboard(ev cef.Event) {
	b.mu.Lock()
	visible, active := b.stageVisible, b.activeHandle
	b.mu.Unlock()
	if !visible || active == 0 {
		b.log.Debug("browser keyboard chord from shell not routed", "module", "browser",
			"handle", ev.Handle, "windows_key_code", ev.Keyboard.WindowsKeyCode,
			"modifiers", ev.Keyboard.Modifiers, "goos", runtime.GOOS,
			"cause", "browser_surface_not_visible", "stage_visible", visible, "active_handle", active)
		return
	}
	b.log.Debug("browser keyboard chord from shell routed to the active tab", "module", "browser",
		"shell_handle", ev.Handle, "active_handle", active,
		"windows_key_code", ev.Keyboard.WindowsKeyCode, "modifiers", ev.Keyboard.Modifiers)
	ev.Handle = active
	b.routeKeyboardShortcut(ev)
}
