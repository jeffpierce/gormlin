//go:build !linux && !darwin && !windows

package fs

import (
	"fmt"
	"os"
)

func publishFile(source, destination string, overwrite bool) error {
	if overwrite {
		return os.Rename(source, destination)
	}
	return fmt.Errorf("atomic no-replace rename is unavailable on this platform; destination unchanged")
}
