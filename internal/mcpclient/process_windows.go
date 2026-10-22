//go:build windows

package mcpclient

import (
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"syscall"
)

func hideConsole(command *procspawn.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
