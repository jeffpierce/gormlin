//go:build !windows

package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

// systemFileOpener opens a file for editing with the desktop's own handler:
// macOS's default text editor, or the freedesktop opener elsewhere. It is
// named by its absolute path so the editor launch never searches PATH again.
func systemFileOpener() (string, []string) {
	if runtime.GOOS == "darwin" {
		return "/usr/bin/open", []string{"-t"}
	}
	program, err := exec.LookPath("xdg-open")
	if err != nil {
		return "", nil
	}
	if absolute, err := filepath.Abs(program); err == nil {
		return absolute, nil
	}
	return "", nil
}
