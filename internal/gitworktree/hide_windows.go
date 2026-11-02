//go:build windows

package gitworktree

import (
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"syscall"
)

func hide(cmd *procspawn.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
