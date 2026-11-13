//go:build windows

package runartifacts

import (
	"os/exec"
	"syscall"
)

// hideProcess starts a Git read with no console of its own. Gormlin is a
// windowed program on Windows, so a console child started without this would
// open a console window for every read.
func hideProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
