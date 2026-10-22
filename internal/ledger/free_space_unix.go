//go:build !windows

package ledger

import "golang.org/x/sys/unix"

// availableDiskBytes is the space an unprivileged writer may use in dir.
func availableDiskBytes(dir string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(dir, &stat); err != nil {
		return 0, err
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}
