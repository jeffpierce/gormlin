//go:build windows

package artifactsvc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func systemExe(name string) (string, error) {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = os.Getenv("windir")
	}
	if root == "" {
		return "", fmt.Errorf("SystemRoot is not set")
	}
	path := filepath.Join(root, name)
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not available", path)
	}
	return path, nil
}

// openCommand hands the file to the shell's file handler (the same opener a
// downloaded file uses), by absolute path so PATH is never searched.
func openCommand(path string) (*exec.Cmd, error) {
	program, err := systemExe(`System32\rundll32.exe`)
	if err != nil {
		return nil, err
	}
	return exec.Command(program, "url.dll,FileProtocolHandler", path), nil
}

// revealCommand selects the file in Explorer. Explorer wants /select,"path" as
// one quoted token, so the command line is given verbatim.
func revealCommand(path string) (*exec.Cmd, error) {
	program, err := systemExe("explorer.exe")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(program)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + program + `" /select,"` + path + `"`}
	return cmd, nil
}
