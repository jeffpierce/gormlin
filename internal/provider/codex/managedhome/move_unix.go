//go:build !windows

package managedhome

import (
	"errors"
	"os"
	"syscall"
)

func retryablePreparationLock(err error) bool {
	return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
}
func renameHomeDirectory(root, source, target string) error {
	if err := checkedHomeMove(root, source, target); err != nil {
		return err
	}
	return os.Rename(source, target)
}
