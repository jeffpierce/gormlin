//go:build windows

package managedhome

import (
	"errors"

	"golang.org/x/sys/windows"
)

func publishInitializedPath(source, target string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	// Same-volume move only, with neither replacement nor copy/delete fallback.
	// This is for never-published staging, NOT continuously locked legacy homes.
	err = windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
	if errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
		return resourceCause("home_publication_unsupported", err)
	}
	return err
}

// Each staged file is synced before MoveFileEx(WRITE_THROUGH). Windows does
// not expose the Unix directory fsync contract here; power-loss durability on
// the actual volume still requires native qualification.
func syncInitializedDirectory(string) error { return nil }
