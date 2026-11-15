//go:build linux

package managedhome

import (
	"errors"

	"golang.org/x/sys/unix"
)

func publishInitializedPath(source, target string) error {
	// Unsupported filesystems/kernels hold; never fall back to overwriting rename.
	err := unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, target, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EINVAL) {
		return resourceCause("home_publication_unsupported", err)
	}
	return err
}
