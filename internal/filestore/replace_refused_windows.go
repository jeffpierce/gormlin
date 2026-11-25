//go:build windows

package filestore

import (
	"errors"

	"golang.org/x/sys/windows"
)

// replaceRefused reports a rename refused because the replaced file is open: access denied (a handle that shares
// delete) or a sharing violation (one that does not).
func replaceRefused(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}
