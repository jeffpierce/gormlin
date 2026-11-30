//go:build windows

package filestore

import (
	"errors"

	"golang.org/x/sys/windows"
)

// appendRefused reports whether an open for append failed because another handle
// on the file excludes writes: a sharing violation, or the lock violation
// Windows reports for the same collision. Anything else (permissions, a folder
// that cannot be created) will not clear by waiting.
func appendRefused(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}
