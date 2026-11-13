//go:build !windows

package fs

import (
	"errors"
	"syscall"
)

// isEXDEV recognizes only the kernel's cross-device errno. The earlier Unix
// helper did the same; unrelated rename errors must not copy.
func isEXDEV(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == syscall.EXDEV
}
