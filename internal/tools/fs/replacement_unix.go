//go:build !windows

package fs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func publishReplacement(stage, destination string, existing bool) error {
	if err := publishFile(stage, destination, existing); err != nil {
		return err
	}
	return syncParent(destination)
}

// syncParent flushes the directory holding path. A rename changes the
// directory, not the file; until the directory reaches disk a power loss can
// bring back the old name. The file's own bytes were synced before the rename.
// A filesystem that cannot sync a directory (EINVAL, ENOTSUP) has nothing to
// flush. Any other failure is reported as uncertain: the new name is already
// visible, and only its durability is unknown.
func syncParent(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	return syncFolder(dir, err, path)
}

// syncFolder is syncParent for a folder that is already open, or whose open
// failed with err. It closes the folder.
func syncFolder(dir *os.File, err error, path string) error {
	if err == nil {
		err = dir.Sync()
		if closeErr := dir.Close(); err == nil {
			err = closeErr
		}
	}
	if err == nil || errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) {
		return nil
	}
	return &publicationUncertain{err: fmt.Errorf("%q is in place, but its directory could not be flushed to disk: %w", path, err)}
}
