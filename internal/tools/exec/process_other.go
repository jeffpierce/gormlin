//go:build !windows && !unix

package exec

import "github.com/jeffpierce/gormlin/internal/procspawn"

func configureProbeProcess(_ *procspawn.Cmd) {}

func outputProbe(cmd *procspawn.Cmd) ([]byte, error) { return cmd.Output() }

func processDetails(cmd *procspawn.Cmd) (string, int) {
	if cmd == nil || cmd.Process == nil {
		return "direct_child", 0
	}
	return "direct_child", cmd.Process.Pid
}

func configureProcessTree(cmd *procspawn.Cmd, _ string) {}

func killProcessTree(cmd *procspawn.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
