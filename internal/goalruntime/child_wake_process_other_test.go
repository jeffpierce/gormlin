//go:build !windows

package goalruntime

import "os/exec"

func hideChildWakeProcess(*exec.Cmd) {}
