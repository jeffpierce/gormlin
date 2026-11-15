//go:build darwin

package managedhome

import (
	"errors"

	"golang.org/x/sys/unix"
)

func publishInitializedPath(source, target string) error {
	err := unix.RenamexNp(source, target, unix.RENAME_EXCL)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EINVAL) {
		return resourceCause("home_publication_unsupported", err)
	}
	return err
}
