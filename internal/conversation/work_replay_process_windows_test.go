//go:build windows

package conversation

import (
	"os/exec"
	"syscall"
)

func hideWorkReplayProcess(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }
