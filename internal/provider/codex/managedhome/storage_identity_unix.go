//go:build unix

package managedhome

import (
	"os"
	"syscall"
)

func observeHomeDirectory(path string) (directoryIdentity, error) {
	if err := nativeHomeDirectory(path); err != nil {
		return directoryIdentity{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return directoryIdentity{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return directoryIdentity{}, resourceFailure("home_path_unsafe")
	}
	return directoryIdentity{device: uint64(stat.Dev), file: uint64(stat.Ino), valid: true}, nil
}
