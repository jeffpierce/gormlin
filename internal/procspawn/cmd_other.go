//go:build !darwin

package procspawn

import (
	"context"
	"os"
	"os/exec"
)

// Cmd is exec.Cmd on every platform except darwin.
type Cmd = exec.Cmd

// Command is exec.Command.
func Command(name string, arg ...string) *Cmd { return exec.Command(name, arg...) }

// CommandContext is exec.CommandContext.
func CommandContext(ctx context.Context, name string, arg ...string) *Cmd {
	return exec.CommandContext(ctx, name, arg...)
}

// StartProcess is os.StartProcess.
func StartProcess(name string, argv []string, attr *os.ProcAttr) (*os.Process, error) {
	return os.StartProcess(name, argv, attr)
}
