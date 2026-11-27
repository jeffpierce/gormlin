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
