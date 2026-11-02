//go:build windows

package exec

import (
	"errors"
	"os/exec"
	"strconv"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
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

// confineCommand creates cmd with the declared confinement's token (set after
// configureProcessTree); the returned func closes the token after the run.
func confineCommand(cmd *exec.Cmd, c seam.ChildConfinement) (func(), error) {
	if c == "" {
		return func() {}, nil
	}
	token, err := sandbox.ChildToken(c)
	if err != nil {
		return nil, err
	}
	cmd.SysProcAttr.Token = syscall.Token(token)
	return func() { token.Close() }, nil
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
