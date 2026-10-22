//go:build windows

package managedhome

import (
	"errors"
	"golang.org/x/sys/windows"
)

func retryablePreparationLock(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// A locked Windows directory is retained via the exact physical storage alias.
// Its lock pathname must remain continuously discoverable by older actors.
func renameHomeDirectory(root, source, target string) error {
	if err := checkedHomeMove(root, source, target); err != nil {
		return err
	}
	return resourceFailure("directory_rename_with_lock_unavailable")
}
