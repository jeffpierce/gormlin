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

// connectionClosedErrno reports a connection the peer closed or reset under
// a read or a write: ECONNRESET, EPIPE ("broken pipe", writing to a socket the
// server closed) or ECONNABORTED.
func connectionClosedErrno(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNABORTED)
}
