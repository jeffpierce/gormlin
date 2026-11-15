// Package signinterminal owns private, per-launch visible-terminal scripts.
package signinterminal

import (
	"os"
	"path/filepath"
	"strings"
)

// Script creates immutable launch input. The terminal removes it on shell exit;
// callers remove it only when launch failed, never after asynchronous handoff.
func Script(body string) (string, error) {
	dir, err := os.MkdirTemp("", "gormlin-signin-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "signin.command")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	cleanup := "rm -f -- " + quote(path) + "; rmdir -- " + quote(dir)
	script := "#!/bin/sh\ntrap " + quote(cleanup) + " EXIT\n" + strings.TrimPrefix(body, "#!/bin/sh\n") +
		"\nprintf 'Press Enter to close this window.\\n'\nread -r answer\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return path, nil
}

// Remove is only called for a script created by Script when launch failed.
func Remove(path string) { _ = os.Remove(path); _ = os.Remove(filepath.Dir(path)) }
