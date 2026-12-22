//go:build !windows

package hostgit

import (
	"os"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/procspawn"
)

// ownTree gives git a process group of its own, so a cancelled or timed-out
// command ends with everything it started.
func ownTree(cmd *procspawn.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

func linkDir(target, link string) error { return os.Symlink(target, link) }

func openNoWait(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

func sameDevice(a, b os.FileInfo) bool {
	one, ok := a.Sys().(*syscall.Stat_t)
	other, okOther := b.Sys().(*syscall.Stat_t)
	return !ok || !okOther || one.Dev == other.Dev
}
