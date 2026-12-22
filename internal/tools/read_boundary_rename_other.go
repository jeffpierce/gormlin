//go:build !linux && !darwin && !windows

package tools

import "errors"

func renameatNoReplace(int, string, int, string) error {
	return errors.New("atomic no-replace rename is unavailable on this platform; destination unchanged")
}
