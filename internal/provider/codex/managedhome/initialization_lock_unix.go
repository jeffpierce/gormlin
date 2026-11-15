//go:build unix

package managedhome

import (
	"io"
	"os"
	"syscall"
)

func emptyCoordinationLock(lock io.Closer) error {
	f, ok := lock.(*os.File)
	if !ok {
		return resourceFailure("manifest_missing_lock_unsafe")
	}
	info, err := f.Stat()
	if err != nil {
		return resourceCause("manifest_missing_lock_unsafe", err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	pathInfo, pathErr := os.Lstat(f.Name())
	if !ok || !info.Mode().IsRegular() || info.Size() != 0 || stat.Nlink != 1 || pathErr != nil || !os.SameFile(info, pathInfo) || pathInfo.Mode()&os.ModeSymlink != 0 {
		return resourceCause("manifest_missing_lock_unsafe", pathErr)
	}
	return nil
}
