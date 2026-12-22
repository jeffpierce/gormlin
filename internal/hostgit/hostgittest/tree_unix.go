//go:build !windows

package hostgittest

import (
	"os/exec"
	"syscall"
)

// ownTree ends everything git started with it when the time is up.
func ownTree(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
