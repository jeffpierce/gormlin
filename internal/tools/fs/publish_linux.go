package fs

import (
	"os"

	"golang.org/x/sys/unix"
)

func publishFile(source, destination string, overwrite bool) error {
	if overwrite {
		return os.Rename(source, destination)
	}
	if err := renameNoReplace(source, destination); err != nil {
		return &os.LinkError{Op: "rename_noreplace", Old: source, New: destination, Err: err}
	}
	return nil
}

func renameNoReplace(source, destination string) error {
	return unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, destination, unix.RENAME_NOREPLACE)
}
