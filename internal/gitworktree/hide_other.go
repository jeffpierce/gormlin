//go:build !windows

package gitworktree

import "os/exec"

func hide(*exec.Cmd) {}
