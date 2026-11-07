package main

import (
	"runtime"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// logShellKeyboard records a keyboard event from the shell's own view. The
// native handler does not forward browser chords from the shell: they reach
// the frontend's DOM listeners (useBrowserChromeKeys, useBrowserShortcuts),
// which own the answer-first Ctrl+W and the address-field behavior. An event
// that still arrives here is logged instead of vanishing in the fan-out.
func (b *browserWiring) logShellKeyboard(ev cef.Event) {
	b.log.Debug("browser keyboard event from shell not routed by the host", "module", "browser",
		"handle", ev.Handle, "windows_key_code", ev.Keyboard.WindowsKeyCode,
		"modifiers", ev.Keyboard.Modifiers, "goos", runtime.GOOS,
		"cause", "shell_chords_belong_to_the_frontend")
}
