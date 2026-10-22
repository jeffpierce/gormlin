//go:build unix

package appserver

import (
	"github.com/jeffpierce/gormlin/internal/procspawn"

	"github.com/jeffpierce/gormlin/internal/procgroup"
)

func prepareChildProcess(cmd *procspawn.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = procgroup.Attr()
	cmd.WaitDelay = childWaitDelay
	cmd.Cancel = func() error { return killProcessTree(cmd) }
}

func killProcessTree(cmd *procspawn.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return procgroup.Kill(cmd.Process.Pid)
}
