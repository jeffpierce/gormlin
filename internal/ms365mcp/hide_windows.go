package ms365mcp

import (
	"syscall"

	"github.com/jeffpierce/gormlin/internal/procspawn"
)

func hide(command *procspawn.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
