//go:build windows

package mcpclient

import (
	"errors"
	"syscall"
)

// wsaeConnRefused is WSAECONNREFUSED, the Winsock error ConnectEx returns
// ("connectex: No connection could be made because the target machine
// actively refused it."). syscall.ECONNREFUSED on Windows is an invented
// constant that ConnectEx never returns, so it is matched by number.
const wsaeConnRefused syscall.Errno = 10061

func dialRefusedErrno(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == wsaeConnRefused || errno == syscall.ECONNREFUSED)
}

// wsaeConnAborted and wsaeConnReset are the Winsock numbers for a connection
// the peer or the stack ended (WSAECONNABORTED, WSAECONNRESET); the syscall
// package's ECONNRESET and ECONNABORTED on Windows are invented constants.
const (
	wsaeConnAborted syscall.Errno = 10053
	wsaeConnReset   syscall.Errno = 10054
)

func connectionClosedErrno(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case wsaeConnAborted, wsaeConnReset, syscall.ECONNRESET, syscall.ECONNABORTED, syscall.EPIPE:
		return true
	}
	return false
}
