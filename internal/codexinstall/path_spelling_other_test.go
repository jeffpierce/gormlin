//go:build !windows

package codexinstall

// Non-Windows filesystems spell a file one way, so this comparison is the exact
// cleaned string comparison the discovery test has always made.

import "path/filepath"

func sameExecutablePath(left, right string) bool {
	return filepath.Clean(left) == filepath.Clean(right)
}
