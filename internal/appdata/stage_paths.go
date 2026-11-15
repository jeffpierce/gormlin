package appdata

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Only directory entries created inside this private stage may be traversed.
// Lstat is intentional: EvalSymlinks would accept a link back into the stage,
// which would still alias another profile entry instead of preserving it.
func checkStageParents(stage, destination string, create bool) error {
	rel, err := filepath.Rel(stage, destination)
	if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("appdata: destination escapes staging directory")
	}
	current := stage
	components := strings.Split(filepath.Dir(rel), string(filepath.Separator))
	for i := -1; i < len(components); i++ {
		if i >= 0 {
			if components[i] == "." {
				continue
			}
			current = filepath.Join(current, components[i])
		}
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) && create && i >= 0 {
			if err := os.Mkdir(current, 0o700); err != nil {
				return fmt.Errorf("appdata: create staged parent: %w", err)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("appdata: inspect staged parent: %w", err)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("appdata: staged parent is not a real directory: %s", current)
		}
	}
	return nil
}

func prepareStageParents(stage, destination string) error {
	return checkStageParents(stage, destination, true)
}
