//go:build windows

package filestore

import (
	"errors"

	"golang.org/x/sys/windows"
)

// The probe is closed before rename: on Windows an open DELETE handle can
// itself prevent replacement. A later racing reader can still make rename
// fail; that later outcome must remain unconfirmed.
func replacementSharingProbe(path string) (bool, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, nil
	}
	handle, err := windows.CreateFile(name, windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return true, err
	}
	if err != nil {
		return false, nil
	}
	_ = windows.CloseHandle(handle)
	return false, nil
}
