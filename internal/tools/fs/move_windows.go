//go:build windows

package fs

import (
	"errors"
	"syscall"
)

// isEXDEV recognizes Windows ERROR_NOT_SAME_DEVICE, matching the earlier
// implementation rather than treating every rename failure as a
// cross-filesystem move.
func isEXDEV(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == syscall.Errno(17)
}
