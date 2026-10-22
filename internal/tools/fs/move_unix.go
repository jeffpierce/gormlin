//go:build !windows

package fs

import (
	"errors"
	"syscall"
)

// isEXDEV recognizes only the kernel's cross-device errno. The quarry's Unix
// helper is file_move_unix.go:10-17; unrelated rename errors must not copy.
func isEXDEV(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == syscall.EXDEV
}
