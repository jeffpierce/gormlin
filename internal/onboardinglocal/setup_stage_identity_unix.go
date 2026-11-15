//go:build unix

package onboardinglocal

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// This is an observation, not authority to delete a path after restart.
func setupStageIdentity(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("setup staging directory identity unavailable")
	}
	return fmt.Sprintf("unix:%x:%x", uint64(stat.Dev), uint64(stat.Ino)), nil
}
