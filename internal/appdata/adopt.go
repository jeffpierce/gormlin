package appdata

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// Options names the caller-selected legacy profile and release root.
type Options struct {
	// SourceRoot is deliberately explicit: callers select the old profile.
	SourceRoot string
	TargetRoot string
	// Ownership must remain held through adoption and subsequent profile use.
	Ownership *singleinstance.Holder
}

// Receipt reports path and integrity metadata without profile contents.
// Adoption copies the data root folder and nothing else.
type Receipt struct {
	Outcome    string
	SourceRoot string
	TargetRoot string
	// RelocationRoots are the source roots whose owned paths may still be
	// present in the copied settings.
	RelocationRoots []string
	FileCount       int64
	ByteCount       int64
	TreeSHA256      string
	StartedAt       time.Time
	FinishedAt      time.Time
}

// Adopt copies an explicitly selected profile without changing its source.
// Initialized targets are untouched; interrupted targets are merged and parked.
// The caller must hold the stable target-root claim throughout this operation.
func Adopt(ctx context.Context, options Options) (Receipt, error) {
	var empty Receipt
	if ctx == nil {
		ctx = context.Background()
	}
	if options.SourceRoot == "" {
		return empty, errors.New("appdata: explicit source root is empty")
	}
	if options.TargetRoot == "" {
		return empty, errors.New("appdata: target root is empty")
	}
	source, err := filepath.Abs(filepath.Clean(options.SourceRoot))
	if err != nil {
		return empty, fmt.Errorf("appdata: resolve explicit source root: %w", err)
	}
	target, err := filepath.Abs(filepath.Clean(options.TargetRoot))
	if err != nil {
		return empty, fmt.Errorf("appdata: resolve target root: %w", err)
	}
	selectedSource := source
	source, err = canonicalProfilePath(source)
	if err != nil {
		return empty, fmt.Errorf("appdata: resolve source identity: %w", err)
	}
	target, err = singleinstance.ResolveRoot(target)
	if err != nil {
		return empty, fmt.Errorf("appdata: resolve target identity: %w", err)
	}
	if !options.Ownership.OwnsRoot(target) {
		return empty, errors.New("appdata: adoption requires the live target-root ownership claim")
	}
	if samePath(source, target) || isWithin(source, target) || isWithin(target, source) {
		return empty, errors.New("appdata: source and target roots overlap")
	}
	info, err := os.Stat(source)
	if err != nil {
		return empty, fmt.Errorf("appdata: inspect source root: %w", err)
	}
	if !info.IsDir() {
		return empty, errors.New("appdata: source root is not a directory")
	}
	if err := restoreParkedTarget(target, options.Ownership); err != nil {
		return empty, err
	}
	targetInfo, targetErr := os.Lstat(target)
	targetExists := targetErr == nil
	if targetErr != nil && !errors.Is(targetErr, os.ErrNotExist) {
		return empty, fmt.Errorf("appdata: inspect target root: %w", targetErr)
	}
	if targetExists {
		if !targetInfo.IsDir() {
			return Receipt{Outcome: "target_exists", SourceRoot: source, TargetRoot: target}, nil
		}
		containsDB, err := targetContainsDatabase(target)
		if err != nil {
			return empty, err
		}
		if containsDB {
			slog.Info("profile adoption left an initialized target alone", "module", "appdata",
				"source", source, "target", target)
			return Receipt{Outcome: "target_initialized", SourceRoot: source, TargetRoot: target}, nil
		}
	}

	started := time.Now().UTC()
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return empty, fmt.Errorf("appdata: create target parent: %w", err)
	}
	stage, err := os.MkdirTemp(parent, ".gormlin-adopt-*")
	if err != nil {
		return empty, fmt.Errorf("appdata: create staging directory: %w", err)
	}
	defer removeOwnedStage(parent, stage)
	manifest, err := copyTree(ctx, source, stage, info.Mode().Perm())
	if err != nil {
		return empty, err
	}
	if targetExists {
		if err := mergeInterruptedTarget(ctx, stage, target); err != nil {
			return empty, err
		}
		manifest, err = manifestForTree(stage)
		if err != nil {
			return empty, err
		}
	}
	relocationRoots := []string{source}
	if selectedSource != source {
		relocationRoots = append(relocationRoots, selectedSource)
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if !options.Ownership.OwnsRoot(target) {
		return empty, errors.New("appdata: target-root ownership lost before publication")
	}
	// Claim the staged legacy lock inode before exposing it at the target.
	// Older executables must never observe an unlocked publication window.
	if err := options.Ownership.PrepareAdoptionStage(target, stage); err != nil {
		return empty, fmt.Errorf("appdata: protect staged profile publication: %w", err)
	}
	parked := ""
	if targetExists {
		parked, err = parkTarget(target)
		if err != nil {
			return empty, err
		}
	}
	if err := os.Rename(stage, target); err != nil {
		if parked != "" {
			if restoreErr := os.Rename(parked, target); restoreErr != nil {
				return empty, fmt.Errorf("appdata: publish failed; original target remains preserved at %q: %w", parked, errors.Join(err, restoreErr))
			}
		}
		return empty, fmt.Errorf("appdata: publish verified profile: %w", err)
	}
	outcome := "copied"
	if targetExists {
		outcome = "recovered_interrupted_target"
	}
	finished := time.Now().UTC()
	slog.Info("profile adopted", "module", "appdata", "outcome", outcome, "source", source, "target", target,
		"files", manifest.FileCount, "bytes", manifest.ByteCount, "tree_sha256", manifest.TreeSHA256,
		"preserved_target", parked,
		"elapsed_ms", finished.Sub(started).Milliseconds())
	return Receipt{Outcome: outcome, SourceRoot: source, TargetRoot: target,
		RelocationRoots: relocationRoots,
		FileCount:       manifest.FileCount, ByteCount: manifest.ByteCount,
		TreeSHA256: manifest.TreeSHA256,
		StartedAt:  started, FinishedAt: finished}, nil
}

func removeOwnedStage(parent, stage string) {
	resolvedParent, parentErr := filepath.Abs(parent)
	resolvedStage, stageErr := filepath.Abs(stage)
	if parentErr == nil && stageErr == nil && filepath.Dir(resolvedStage) == resolvedParent {
		info, err := os.Lstat(resolvedStage)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return
		}
		_ = filepath.WalkDir(resolvedStage, func(path string, entry os.DirEntry, err error) error {
			if err == nil {
				if entry.IsDir() {
					_ = os.Chmod(path, 0o700)
				} else if entry.Type()&os.ModeSymlink == 0 {
					_ = os.Chmod(path, 0o600)
				}
			}
			return nil
		})
		_ = os.RemoveAll(resolvedStage)
	}
}

func samePath(a, b string) bool {
	resolvedA, errA := canonicalProfilePath(a)
	resolvedB, errB := canonicalProfilePath(b)
	if errA == nil && errB == nil {
		a, b = resolvedA, resolvedB
	} else {
		a, b = filepath.Clean(a), filepath.Clean(b)
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func isWithin(parent, child string) bool {
	resolvedParent, errParent := canonicalProfilePath(parent)
	resolvedChild, errChild := canonicalProfilePath(child)
	if errParent != nil || errChild != nil {
		return false
	}
	parent, child = resolvedParent, resolvedChild
	rel, err := filepath.Rel(parent, child)
	if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) {
		return false
	}
	return !(len(rel) > 3 && rel[:3] == ".."+string(filepath.Separator))
}
