package config

import (
	"log/slog"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/appdata"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ProfileRelocation is supplied only after appdata.Adopt proves that the
// selected source profile was copied into the selected target root.
type ProfileRelocation struct {
	OwnerIdentity   string
	SourceRoot      string
	TargetRoot      string
	AdoptionReceipt appdata.Receipt
}

func relocationRoots(value *ProfileRelocation) ([]string, string, error) {
	if value == nil || value.OwnerIdentity == "" || value.SourceRoot == "" || value.TargetRoot == "" {
		return nil, "", configError(seam.CodeConfigInvalid, "profile_relocation_owner_missing", "The copied profile relocation owner is incomplete.")
	}
	source, err := filepath.Abs(filepath.Clean(value.SourceRoot))
	if err != nil {
		return nil, "", err
	}
	target, err := filepath.Abs(filepath.Clean(value.TargetRoot))
	if err != nil {
		return nil, "", err
	}
	if sameConfigPath(source, target) || configPathWithin(source, target) || configPathWithin(target, source) {
		return nil, "", configError(seam.CodeConfigInvalid, "profile_relocation_roots_overlap", "The copied profile source and target must be separate roots.")
	}
	receiptSource, err := filepath.Abs(filepath.Clean(value.AdoptionReceipt.SourceRoot))
	if err != nil {
		return nil, "", err
	}
	receiptTarget, err := filepath.Abs(filepath.Clean(value.AdoptionReceipt.TargetRoot))
	if err != nil {
		return nil, "", err
	}
	if !sameConfigPath(receiptSource, source) || !sameConfigPath(receiptTarget, target) ||
		(value.AdoptionReceipt.Outcome != "copied" && value.AdoptionReceipt.Outcome != "recovered_interrupted_target") {
		return nil, "", configError(seam.CodeConfigInvalid, "profile_relocation_copy_unproven", "The copied profile folder could not be verified for relocation.")
	}
	roots := value.AdoptionReceipt.RelocationRoots
	if len(roots) == 0 {
		roots = []string{source}
	}
	foundSource := false
	clean := make([]string, 0, len(roots))
	for _, root := range roots {
		absolute, pathErr := filepath.Abs(filepath.Clean(root))
		if pathErr != nil || !filepath.IsAbs(root) {
			return nil, "", configError(seam.CodeConfigInvalid, "profile_relocation_roots_invalid", "The verified copied profile roots are malformed.")
		}
		if sameConfigPath(absolute, source) {
			foundSource = true
		}
		duplicate := false
		for _, existing := range clean {
			if sameConfigPath(existing, absolute) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			clean = append(clean, absolute)
		}
	}
	if !foundSource {
		return nil, "", configError(seam.CodeConfigInvalid, "profile_relocation_roots_invalid", "The verified copied profile roots are incomplete.")
	}
	return clean, target, nil
}

func relocateOwnedPath(path string, sources []string, target string) (string, bool, error) {
	if path == "" {
		return path, false, nil
	}
	clean, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", false, err
	}
	var matched string
	for _, source := range sources {
		if sameConfigPath(clean, source) || configPathWithin(source, clean) {
			if len(source) > len(matched) {
				matched = source
			}
		}
	}
	if matched == "" {
		return path, false, nil
	}
	rel, err := filepath.Rel(matched, clean)
	if err != nil || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path, false, nil
	}
	return filepath.Join(target, rel), true, nil
}

func rebaseProfileConfig(cfg Config, relocation *ProfileRelocation) (Config, bool, error) {
	sources, target, err := relocationRoots(relocation)
	if err != nil {
		return Config{}, false, err
	}
	changed := false
	paths := []*string{&cfg.BootstrapConfigPath, &cfg.DataRoot, &cfg.LedgerPath, &cfg.ShellUDF, &cfg.MemoryDatabaseDirectory}
	for _, path := range paths {
		updated, didChange, err := relocateOwnedPath(*path, sources, target)
		if err != nil {
			return Config{}, false, err
		}
		if didChange {
			*path, changed = updated, true
		}
	}
	return cfg, changed, nil
}

// RelocateProfilePaths returns a copy of seed with Gormlin-owned paths beneath
// the selected source profile rebased beneath its verified adopted target.
// The seed itself is not modified, and operator-owned paths remain unchanged.
func RelocateProfilePaths(seed Config, relocation *ProfileRelocation) (Config, error) {
	relocated, _, err := rebaseProfileConfig(seed, relocation)
	return relocated, err
}

func sameConfigPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func configPathWithin(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != "." && rel != ".." && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// applyProfileRelocation rebases the saved Gormlin-owned paths from the source
// root to the adopted target root. changed reports whether the caller must
// persist the result.
func applyProfileRelocation(relocation *ProfileRelocation, snapshot Snapshot) (Snapshot, bool, error) {
	if relocation == nil {
		return snapshot, false, nil
	}
	old := snapshot.Config
	updated, changed, err := rebaseProfileConfig(old, relocation)
	if err != nil {
		return Snapshot{}, false, err
	}
	if !changed {
		return Snapshot{Config: updated, Revision: snapshot.Revision}, false, nil
	}
	if updated.BootstrapConfigPath == old.BootstrapConfigPath {
		return Snapshot{}, false, configError(seam.CodeConfigInvalid, "profile_relocation_bootstrap_unmapped", "The selected profile bootstrap path is outside its source root.")
	}
	if snapshot.Revision >= uint64(^uint64(0)>>1) {
		return Snapshot{}, false, configError(seam.CodeConfigInvalid, "revision_exhausted", "The settings revision cannot advance.")
	}
	updated, err = validateSnapshot(updated)
	if err != nil {
		return Snapshot{}, false, err
	}
	slog.Info("profile paths relocated", "module", "config", "owner", relocation.OwnerIdentity,
		"source", relocation.SourceRoot, "target", relocation.TargetRoot, "revision", snapshot.Revision+1)
	return Snapshot{Config: updated, Revision: snapshot.Revision + 1}, true, nil
}
