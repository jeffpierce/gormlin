package diag

import (
	"errors"
	"fmt"
	"os"
	"strconv"
)

// RotateAtBoot preserves a log file that another writer will truncate when it
// opens it (CEF's log_file is rewritten by every launch). An existing path
// moves to path.1, path.1..path.(keep-1) shift up one, and path.keep is
// removed, so at most keep previous files survive. A missing path is not an
// error and reports rotated=false. keep must be positive.
func RotateAtBoot(path string, keep int) (bool, error) {
	if path == "" {
		return false, errors.New("diag: rotate path is empty")
	}
	if keep <= 0 {
		return false, fmt.Errorf("diag: rotate keep must be positive, got %d", keep)
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("diag: %s is not a regular file", path)
	}
	numbered := func(i int) string { return path + "." + strconv.Itoa(i) }
	if err := os.Remove(numbered(keep)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("remove %s: %w", numbered(keep), err)
	}
	for i := keep - 1; i >= 1; i-- {
		if err := os.Rename(numbered(i), numbered(i+1)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("rename %s: %w", numbered(i), err)
		}
	}
	if err := os.Rename(path, numbered(1)); err != nil {
		return false, fmt.Errorf("rename %s: %w", path, err)
	}
	return true, nil
}
