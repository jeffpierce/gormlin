//go:build windows

package main

import (
	"os"
	"path/filepath"
)

// systemFileOpener opens a file with its default app through the shell's
// file handler, the same opener a downloaded file uses. It is named by its
// absolute path so the editor launch never searches PATH.
func systemFileOpener() (string, []string) {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = os.Getenv("windir")
	}
	if root == "" {
		return "", nil
	}
	program := filepath.Join(root, "System32", "rundll32.exe")
	if info, err := os.Stat(program); err != nil || !info.Mode().IsRegular() {
		return "", nil
	}
	return program, []string{"url.dll,FileProtocolHandler"}
}
