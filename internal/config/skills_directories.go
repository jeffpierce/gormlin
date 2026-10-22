package config

import (
	"fmt"
	"path/filepath"
	"strings"
)

// EffectiveSkillDirectories returns the configured roots, using the profile's
// skills folder only for legacy nil state. Explicit empty state stays empty.
func EffectiveSkillDirectories(cfg Config) []string {
	if cfg.SkillsDirectories == nil {
		return []string{filepath.Join(cfg.DataRoot, "skills")}
	}
	return cloneStrings(cfg.SkillsDirectories)
}

func validateSkillsDirectories(directories []string) error {
	for index, directory := range directories {
		if strings.TrimSpace(directory) == "" {
			return &FieldError{Field: "skills.dirs", Reason: fmt.Sprintf("entry %d must contain a directory path", index+1)}
		}
	}
	return nil
}

func renderSkillsDirectories(cfg Config) string {
	return strings.Join(EffectiveSkillDirectories(cfg), ";")
}
