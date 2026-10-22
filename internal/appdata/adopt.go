package appdata

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// Options names the caller-selected legacy profile and release root.
type Options struct {
	// SourceRoot is deliberately explicit: callers select the old profile.
	SourceRoot string
	TargetRoot string
	// SourceLedgerPath selects the configuration authority's active SQLite
	// ledger when it is not the canonical ledger/gormlin-ledger.db path.
	SourceLedgerPath string
}

// Receipt reports path and integrity metadata without profile contents.
type Receipt struct {
	Outcome              string
	RecoveryCause        string
	SourceRoot           string
	TargetRoot           string
	SourceLedgerRelative string
	TargetLedgerRelative string
	// RelocationRoots are verified prior/current profile roots whose owned
	// paths may still be present in the copied configuration snapshot.
	RelocationRoots []string
	CopyID          string
	FileCount       int64
	ByteCount       int64
	TreeSHA256      string
	LedgerBackup    *ledger.BackupManifest
	StartedAt       time.Time
	FinishedAt      time.Time
}

// Adopt copies an explicitly selected profile into an absent target. It never
// changes the source, and an existing target is left byte-for-byte alone.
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
	if err := restoreParkedTarget(target); err != nil {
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
			recovered, ok, err := recoverLineage(ctx, source, target, options.SourceLedgerPath)
			if err != nil {
				return empty, err
			}
			if ok {
				return recovered, nil
			}
			if recovered.Outcome != "" {
				return recovered, nil
			}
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
	manifest, err := copyTree(ctx, source, stage, info.Mode().Perm(), options.SourceLedgerPath)
	if err != nil {
		return empty, err
	}
	if targetExists {
		if err := mergeInterruptedTarget(ctx, stage, target); err != nil {
			return empty, err
		}
		ledgerBackup := manifest.LedgerBackup
		manifest, err = manifestForTree(stage)
		if err != nil {
			return empty, err
		}
		manifest.LedgerBackup = ledgerBackup
	}
	copyID, sourceLedgerRelative, targetLedgerRelative := "", "", ""
	relocationRoots := []string{}
	if manifest.LedgerBackup != nil {
		var err error
		sourceLedgerRelative, err = selectedLedgerRelative(source, options.SourceLedgerPath)
		if err != nil {
			return empty, err
		}
		relocationRoots, err = sourceProfileRelocationRoots(source, sourceLedgerRelative, manifest.LedgerBackup)
		if err != nil {
			return empty, err
		}
		targetRoots := append(append([]string(nil), relocationRoots...), target)
		if err := preservePriorLineage(stage, source, target); err != nil {
			return empty, err
		}
		ledgerBackup := manifest.LedgerBackup
		manifest, err = manifestForTree(stage)
		if err != nil {
			return empty, err
		}
		manifest.LedgerBackup = ledgerBackup
		lineage, err := writeLineage(stage, source, target, sourceLedgerRelative, manifest, *ledgerBackup, targetRoots)
		if err != nil {
			return empty, err
		}
		copyID, targetLedgerRelative = lineage.CopyID, sourceLedgerRelative
	}
	if err := ctx.Err(); err != nil {
		return empty, err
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
			_ = os.Rename(parked, target)
		}
		return empty, fmt.Errorf("appdata: publish verified profile: %w", err)
	}
	outcome := "copied"
	if targetExists {
		outcome = "recovered_interrupted_target"
	}
	return Receipt{Outcome: outcome, SourceRoot: source, TargetRoot: target,
		SourceLedgerRelative: sourceLedgerRelative, TargetLedgerRelative: targetLedgerRelative, CopyID: copyID,
		RelocationRoots: relocationRoots,
		FileCount:       manifest.FileCount, ByteCount: manifest.ByteCount,
		TreeSHA256: manifest.TreeSHA256, LedgerBackup: manifest.LedgerBackup,
		StartedAt: started, FinishedAt: time.Now().UTC()}, nil
}

func removeOwnedStage(parent, stage string) {
	resolvedParent, parentErr := filepath.Abs(parent)
	resolvedStage, stageErr := filepath.Abs(stage)
	if parentErr == nil && stageErr == nil && filepath.Dir(resolvedStage) == resolvedParent {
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
