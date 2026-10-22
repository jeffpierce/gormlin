package appdata

import (
	"errors"
	"os"
	"path/filepath"
)

// canonicalProfilePath resolves existing symlink components and retains any
// missing suffix, giving containment checks one filesystem identity.
func canonicalProfilePath(path string) (string, error) {
	path, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	probe := path
	var missing []string
	for {
		resolved, resolveErr := filepath.EvalSymlinks(probe)
		if resolveErr == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !errors.Is(resolveErr, os.ErrNotExist) {
			return "", resolveErr
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return "", resolveErr
		}
		missing = append(missing, filepath.Base(probe))
		probe = parent
	}
}
