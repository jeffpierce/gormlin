package goalruntime

import (
	"os/exec"
	"syscall"
)

func hideChildWakeProcess(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }
