package hostgittest

import (
	"os/exec"
	"strconv"
)

// ownTree ends everything git started with it when the time is up.
func ownTree(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		return exec.Command("taskkill.exe", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F").Run()
	}
}
