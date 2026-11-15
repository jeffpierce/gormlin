package singleinstance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ResolveRoot is read-only. Resolve existing directory aliases before deriving
// an ownership name, including an existing parent of a not-yet-created root.
// The returned absolute spelling must also be used to open the data.
func ResolveRoot(root string) (string, error) {
	if root == "" {
		return "", errors.New("singleinstance: empty data root")
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	parent := absolute
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(parent)
		if err == nil {
			info, statErr := os.Stat(resolved)
			if statErr != nil {
				return "", statErr
			}
			if !info.IsDir() {
				return "", fmt.Errorf("singleinstance: root ancestor is not a directory: %s", parent)
			}
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("singleinstance: resolve data root: %w", err)
		}
		// A dangling link is not an absent directory we may create later.
		if info, statErr := os.Lstat(parent); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("singleinstance: dangling data-root link: %s", parent)
		}
		next := filepath.Dir(parent)
		if next == parent {
			return "", fmt.Errorf("singleinstance: data root has no existing ancestor: %w", err)
		}
		missing = append(missing, filepath.Base(parent))
		parent = next
	}
}
