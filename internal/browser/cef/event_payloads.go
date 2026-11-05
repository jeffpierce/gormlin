//go:build windows || darwin || linux

package cef

// ConsoleMessage is the decoded source, line and text of a browser console event.
type ConsoleMessage struct {
	Source  string
	Line    int64
	Message string
}

// LoadEndInfo carries the main-frame HTTP status, or zero when unavailable.
type LoadEndInfo struct{ Status int64 }

// LoadErrorInfo carries CEF's error code and the failed URL.
type LoadErrorInfo struct {
	Code int64
	URL  string
}

type KeyboardShortcutInfo struct {
	WindowsKeyCode int64
	Modifiers      int64
	// Source is empty for the page's own key event and "chrome_command" when
	// Chrome's command layer raised it (Ctrl+wheel zoom, macOS accelerators).
	Source string
}
