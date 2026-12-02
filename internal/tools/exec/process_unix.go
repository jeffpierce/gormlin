//go:build unix

package exec

import (
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/procgroup"
	"github.com/jeffpierce/gormlin/internal/procspawn"
)

func configureProbeProcess(_ *procspawn.Cmd) {}

func outputProbe(cmd *procspawn.Cmd) ([]byte, error) { return cmd.Output() }

func processDetails(cmd *procspawn.Cmd) (string, int) {
	if cmd == nil || cmd.Process == nil {
		return "process_group", 0
	}
	return "process_group", cmd.Process.Pid
}

func configureProcessTree(cmd *procspawn.Cmd, _ string) {
	cmd.SysProcAttr = procgroup.Attr()
	cmd.Cancel = func() error { return killProcessTree(cmd) }
}

func killProcessTree(cmd *procspawn.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if err := procgroup.Kill(cmd.Process.Pid); err == nil {
		slog.Info("exec process group termination requested", "module", "tools.exec", "pgid", cmd.Process.Pid, "group_killed", true)
		return nil
	} else if childErr := cmd.Process.Kill(); childErr != nil {
		slog.Error("exec process group kill failed; direct child kill also failed", "module", "tools.exec", "pgid", cmd.Process.Pid, "cause", err.Error())
		return errors.Join(err, childErr)
	} else {
		slog.Warn("exec process group kill failed; killed direct child only", "module", "tools.exec", "pgid", cmd.Process.Pid, "cause", err.Error(), "group_killed", false)
		return err
	}
}
