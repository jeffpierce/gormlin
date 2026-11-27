//go:build !windows

package mcpclient

import (
	"errors"
	"syscall"
)

// dialRefusedErrno reports a refused connection: ECONNREFUSED, which the net
// package returns in an *os.SyscallError under an *net.OpError ("dial tcp …:
// connect: connection refused").
func dialRefusedErrno(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }
