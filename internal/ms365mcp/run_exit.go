package ms365mcp

import "errors"

type exitCoder interface{ ExitCode() int }

// exitCode is the exit status when the process ran and exited, else -1.
func exitCode(err error) int {
	var coder exitCoder
	if errors.As(err, &coder) && coder.ExitCode() >= 0 {
		return coder.ExitCode()
	}
	return -1
}
