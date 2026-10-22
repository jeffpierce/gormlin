package config

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// LocateProfileLedger returns the source-root seed with its active durable
// ledger path selected from read-only evidence. With no Gormlin authority it
// returns the supplied fresh seed anchored to sourceRoot.
func LocateProfileLedger(ctx context.Context, sourceRoot string, seed Config) (Config, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Config{}, err
	}
	root, err := filepath.Abs(filepath.Clean(sourceRoot))
	if err != nil {
		return Config{}, err
	}
	rootIdentity, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Config{}, profileLocateError("profile_root_unavailable", "The selected source profile cannot be inspected.", err)
	}
	info, err := os.Stat(rootIdentity)
	if err != nil || !info.IsDir() {
		if err == nil {
			err = errors.New("selected source root is not a directory")
		}
		return Config{}, profileLocateError("profile_root_invalid", "The selected source profile is not a directory.", err)
	}
	seed.DataRoot = root
	seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")

	candidates := map[string]struct{}{}
	valid := map[string]Config{}
	if seed.LedgerPath != "" {
		path, err := filepath.Abs(filepath.Clean(seed.LedgerPath))
		if err != nil {
			return Config{}, err
		}
		canonical, err := canonicalLocatorPath(path)
		if err != nil {
			return Config{}, profileLocateError("profile_ledger_path_invalid", "The selected profile ledger path cannot be inspected.", err)
		}
		if !configPathWithinOrEqual(rootIdentity, canonical) {
			return Config{}, profileLocateError("profile_ledger_outside_source", "The selected profile ledger is outside the source tree and cannot be adopted automatically.", nil)
		}
		candidates[pathKey(canonical)] = struct{}{}
		resolved, ok, err := inspectProfileCandidate(ctx, rootIdentity, path, true, map[string]bool{})
		if err != nil {
			return Config{}, err
		}
		if ok {
			resolvedPath, pathErr := canonicalLocatorPath(resolved.LedgerPath)
			if pathErr != nil {
				return Config{}, profileLocateError("profile_ledger_path_invalid", "The selected profile ledger path cannot be inspected.", pathErr)
			}
			candidates[pathKey(resolvedPath)] = struct{}{}
			valid[pathKey(resolvedPath)] = resolved
		}
	}

	paths, err := findSQLiteCandidates(ctx, rootIdentity)
	if err != nil {
		if isProfileSourceBusy(err) {
			return Config{}, profileLocateError("profile_source_busy", "The selected source profile is in use. Close applications using it before copying, then try again.", err)
		}
		return Config{}, profileLocateError("profile_ledger_scan_failed", "The selected source profile could not be fully inspected.", err)
	}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return Config{}, err
		}
		key := pathKey(path)
		if _, done := candidates[key]; done {
			continue
		}
		resolved, ok, err := inspectProfileCandidate(ctx, rootIdentity, path, false, map[string]bool{})
		if err != nil {
			return Config{}, err
		}
		if ok {
			resolvedPath, pathErr := canonicalLocatorPath(resolved.LedgerPath)
			if pathErr != nil {
				return Config{}, profileLocateError("profile_ledger_path_invalid", "The selected profile ledger path cannot be inspected.", pathErr)
			}
			valid[pathKey(resolvedPath)] = resolved
		}
	}
	if len(valid) > 1 {
		return Config{}, profileLocateError("profile_ledger_ambiguous", "More than one active Gormlin ledger is bound to the selected source profile.", nil)
	}
	for _, cfg := range valid {
		return cfg, nil
	}
	return seed, nil
}

func inspectProfileCandidate(ctx context.Context, root, path string, exact bool, visiting map[string]bool) (Config, bool, error) {
	if err := ctx.Err(); err != nil {
		return Config{}, false, err
	}
	path, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return Config{}, false, err
	}
	canonical, err := canonicalLocatorPath(path)
	if err != nil {
		return Config{}, false, profileLocateError("profile_ledger_path_invalid", "The selected profile ledger path cannot be inspected.", err)
	}
	if !configPathWithinOrEqual(root, canonical) {
		return Config{}, false, profileLocateError("profile_ledger_redirect_outside_source", "The selected profile ledger points outside the source tree.", nil)
	}
	key := pathKey(canonical)
	if visiting[key] {
		return Config{}, false, profileLocateError("profile_ledger_redirect_cycle", "The selected profile ledger references a cyclic ledger path.", nil)
	}
	visiting[key] = true
	defer delete(visiting, key)
	entry, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, false, nil
	}
	if err != nil {
		if exact {
			return Config{}, false, profileLocateError("profile_ledger_candidate_unreadable", "The configured source ledger cannot be inspected.", err)
		}
		return Config{}, false, nil
	}
	if !entry.Mode().IsRegular() || entry.Mode()&os.ModeSymlink != 0 {
		return Config{}, false, nil
	}
	snapshot, recognized, err := ledger.ReadProfileConfigSnapshot(ctx, path)
	if err != nil {
		if exact || recognized {
			message := "A Gormlin source ledger is present but its active configuration cannot be read."
			if exact {
				message = "The configured source ledger is present but its active configuration cannot be read."
			}
			return Config{}, false, profileLocateError("profile_ledger_candidate_invalid", message, err)
		}
		return Config{}, false, nil
	}
	if !recognized {
		return Config{}, false, nil
	}
	var stored Config
	if err := json.Unmarshal(snapshot.SnapshotJSON, &stored); err != nil {
		return Config{}, false, profileLocateError("profile_ledger_snapshot_invalid", "A Gormlin source ledger has an invalid active configuration snapshot.", err)
	}
	stored, err = validateSnapshot(stored)
	if err != nil {
		return Config{}, false, profileLocateError("profile_ledger_snapshot_invalid", "A Gormlin source ledger has an invalid active configuration snapshot.", err)
	}
	if !sameLocatorPath(stored.DataRoot, root) || !sameLocatorPath(stored.BootstrapConfigPath, filepath.Join(root, "gormlin.json")) {
		return Config{}, false, nil
	}
	selected, err := filepath.Abs(filepath.Clean(stored.LedgerPath))
	if err != nil {
		return Config{}, false, profileLocateError("profile_ledger_path_invalid", "The saved source ledger path is invalid.", err)
	}
	selectedCanonical, err := canonicalLocatorPath(selected)
	if err != nil {
		return Config{}, false, profileLocateError("profile_ledger_path_invalid", "The saved source ledger path is invalid.", err)
	}
	if pathKey(selectedCanonical) != key {
		if _, err := os.Lstat(selected); err != nil {
			return Config{}, false, profileLocateError("profile_ledger_redirect_unavailable", "The selected profile points to an unavailable source ledger.", err)
		}
		return inspectProfileCandidate(ctx, root, selected, true, visiting)
	}
	stored.LedgerPath = selected
	return stored, true, nil
}

func findSQLiteCandidates(ctx context.Context, root string) ([]string, error) {
	var result []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			return walkErr
		}
		if path == root || entry.Type()&os.ModeSymlink != 0 || entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		var header [16]byte
		_, readErr := io.ReadFull(file, header[:])
		closeErr := file.Close()
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return readErr
		}
		if closeErr != nil {
			return closeErr
		}
		if string(header[:]) == "SQLite format 3\x00" {
			abs, err := filepath.Abs(path)
			if err != nil {
				return err
			}
			result = append(result, abs)
		}
		return nil
	})
	return result, err
}

func profileLocateError(cause, message string, err error) error {
	typed := seam.TypedError{Code: seam.CodeConfigInvalid, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "config", Type: cause}}
	if err == nil {
		return typed
	}
	return profileLocateCause{operator: typed, cause: err}
}

type profileLocateCause struct {
	operator seam.TypedError
	cause    error
}

func (e profileLocateCause) Error() string { return e.operator.Error() }

func (e profileLocateCause) Unwrap() []error { return []error{e.operator, e.cause} }

func configPathWithinOrEqual(parent, child string) bool {
	if sameConfigPath(parent, child) {
		return true
	}
	return configPathWithin(parent, child)
}

func pathKey(path string) string {
	clean := filepath.Clean(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}

// canonicalLocatorPath resolves existing symlink components while retaining
// a missing leaf, so path aliases compare by their actual source-tree location.
func canonicalLocatorPath(path string) (string, error) {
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

func sameLocatorPath(a, b string) bool {
	resolvedA, errA := canonicalLocatorPath(a)
	resolvedB, errB := canonicalLocatorPath(b)
	return errA == nil && errB == nil && pathKey(resolvedA) == pathKey(resolvedB)
}
