package fs

import (
	"os"

	"golang.org/x/sys/unix"
)

func publishFile(source, destination string, overwrite bool) error {
	if overwrite {
		return os.Rename(source, destination)
	}
	if err := unix.RenamexNp(source, destination, unix.RENAME_EXCL); err != nil {
		return &os.LinkError{Op: "rename_noreplace", Old: source, New: destination, Err: err}
	}
	return nil
}
