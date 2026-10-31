//go:build windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// openDownloadedFile opens path with its default app, or selects it in
// Explorer when reveal is set. The process is started and reaped in the
// background; Explorer exits non-zero even on success, so its status is not
// read.
func openDownloadedFile(path string, reveal bool) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	var cmd *exec.Cmd
	if reveal {
		cmd = exec.Command("explorer.exe")
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	} else {
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", path)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
