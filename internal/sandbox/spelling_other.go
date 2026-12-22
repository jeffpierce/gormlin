//go:build !windows

package sandbox

import "path/filepath"

// sameSpelling reports that real, a path with its links resolved, is path itself.
func sameSpelling(real, path string) bool { return real == filepath.Clean(path) }
