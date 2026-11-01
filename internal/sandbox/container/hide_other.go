//go:build !windows

package container

import "os/exec"

func hideWindow(*exec.Cmd) {}
