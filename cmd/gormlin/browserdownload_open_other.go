//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// openDownloadedFile opens path with its default app, or reveals it when
// reveal is set (macOS selects the file; Linux opens the containing folder).
func openDownloadedFile(path string, reveal bool) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch {
	case runtime.GOOS == "darwin" && reveal:
		cmd = exec.Command("open", "-R", path)
	case runtime.GOOS == "darwin":
		cmd = exec.Command("open", path)
	case reveal:
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
