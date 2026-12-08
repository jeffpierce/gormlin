package sandbox

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An LPAC package deny does not override an inherited grant to that package
// on every Windows access path. Split the grant around credential branches
// so the excluded files get their explicit deny without a package allow.
func grantLPACBranch(path string, denied []seam.ProjectDeniedPath, grant func(path string, local bool) error) error {
	hasExcludedChild := false
	for _, excluded := range denied {
		if within(excluded.Path, path) {
			return nil
		}
		hasExcludedChild = hasExcludedChild || within(path, excluded.Path)
	}
	if !hasExcludedChild {
		return grant(path, false)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return fmt.Errorf("list LPAC root around protected locations: %w", err)
	}
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			continue // The target needs independent authorization.
		}
		if err := grantLPACBranch(filepath.Join(path, entry.Name()), denied, grant); err != nil {
			return err
		}
	}
	// Set the inheritable ACE after visiting existing children, so granting
	// access to siblings does not merge this ACE into a credential branch.
	return grant(path, true)
}
