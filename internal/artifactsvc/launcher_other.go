//go:build !windows

package artifactsvc

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

// openCommand opens the file with the desktop's default handler.
func openCommand(path string) (*exec.Cmd, error) {
	if runtime.GOOS == "darwin" {
		return exec.Command("/usr/bin/open", path), nil
	}
	program, err := exec.LookPath("xdg-open")
	if err != nil {
		return nil, err
	}
	return exec.Command(program, path), nil
}

// revealCommand shows the file in Finder, or its folder on other desktops.
func revealCommand(path string) (*exec.Cmd, error) {
	if runtime.GOOS == "darwin" {
		return exec.Command("/usr/bin/open", "-R", path), nil
	}
	program, err := exec.LookPath("xdg-open")
	if err != nil {
		return nil, err
	}
	return exec.Command(program, filepath.Dir(path)), nil
}
