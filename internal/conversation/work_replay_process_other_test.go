//go:build !windows

package conversation

import "os/exec"

func hideWorkReplayProcess(*exec.Cmd) {}
