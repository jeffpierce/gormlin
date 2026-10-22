//go:build windows

package exec

import (
	"errors"
	"os/exec"
	"strconv"
	"syscall"
)

// configureProbeProcess keeps the boot-time Git probe out of a transient
// console. It is separate from configureProcessTree so normal exec.run
// cancellation and process-group behavior remain unchanged.
func configureProbeProcess(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

func outputProbe(cmd *exec.Cmd) ([]byte, error) {
	configureProbeProcess(cmd)
	return cmd.Output()
}

func processDetails(cmd *exec.Cmd) (string, int) {
	if cmd == nil || cmd.Process == nil {
		return "taskkill_tree", 0
	}
	return "taskkill_tree", cmd.Process.Pid
}

func configureProcessTree(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
	cmd.Cancel = func() error { return killProcessTree(cmd) }
}

func killProcessTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	// HideWindow keeps the cancellation helper from flashing a console too.
	taskkill := exec.Command("taskkill.exe", "/PID", pid, "/T", "/F")
	taskkill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := taskkill.Run(); err == nil {
		return nil
	} else if killErr := cmd.Process.Kill(); killErr != nil {
		return errors.Join(err, killErr)
	}
	return nil
}
