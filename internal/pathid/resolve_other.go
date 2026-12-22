//go:build !windows

package pathid

import "path/filepath"

func resolveExisting(path string) (string, error) { return filepath.EvalSymlinks(path) }
