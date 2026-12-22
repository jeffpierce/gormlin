//go:build windows

package appserver

import (
	"fmt"
	"os/exec"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"strconv"
	"syscall"
)

const createNoWindow = 0x08000000

func prepareChildProcess(cmd *procspawn.Cmd) {
	if cmd == nil {
		return
	}
	hideChildWindow(cmd)
	cmd.SysProcAttr.Token = syscall.Token(codexToken())
	cmd.WaitDelay = childWaitDelay
	cmd.Cancel = func() error { return killProcessTree(cmd) }
}

func hideChildWindow(cmd *procspawn.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}

func killProcessTree(cmd *procspawn.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	kill := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid))
	hideChildWindow(kill)
	if err := kill.Run(); err != nil {
		if directErr := cmd.Process.Kill(); directErr != nil {
			return fmt.Errorf("appserver: tree termination failed for pid=%d: %w", pid, err)
		}
		return fmt.Errorf("appserver: tree termination failed; direct child killed pid=%d: %w", pid, err)
	}
	return nil
}
