package managedhome

import (
	"path/filepath"
	"strings"
)

// Native path check before every rename: each absolute source, destination and
// parked directory must be a child of the configured managed root.
func checkedHomeMove(root string, paths ...string) error {
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return resourceFailure("adoption_root_invalid")
	}
	for _, path := range paths {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return resourceFailure("adoption_path_invalid")
		}
		relative, err := filepath.Rel(absoluteRoot, absolute)
		if err != nil || relative == "." || relative == ".." || filepath.IsAbs(relative) || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return resourceFailure("adoption_path_outside_root")
		}
	}
	return nil
}
