//go:build !windows && !unix

package appserver

import "github.com/jeffpierce/gormlin/internal/procspawn"

func prepareChildProcess(cmd *procspawn.Cmd) {
	if cmd != nil {
		cmd.WaitDelay = childWaitDelay
		cmd.Cancel = func() error { return killProcessTree(cmd) }
	}
}

func killProcessTree(cmd *procspawn.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
