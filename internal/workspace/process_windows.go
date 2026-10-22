//go:build windows

package workspace

import (
	"os/exec"
	"syscall"
)

// configureProbeProcess keeps the boot-time Git probe out of a transient
// console while leaving the top-level Gormlin process visible.
func configureProbeProcess(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
