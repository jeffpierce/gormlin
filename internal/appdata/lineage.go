package appdata

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

const (
	lineageFilename = ".gormlin-adoption-v1.json"
	lineageMaxBytes = 16 * 1024
)

type profileLineage struct {
	Version              int                   `json:"version"`
	SourceRoot           string                `json:"source_root"`
	TargetRoot           string                `json:"target_root"`
	SourceLedgerRelative string                `json:"source_ledger_relative"`
	TargetLedgerRelative string                `json:"target_ledger_relative"`
	RelocationRoots      []string              `json:"relocation_roots,omitempty"`
	CopyID               string                `json:"copy_id"`
	TreeSHA256           string                `json:"tree_sha256"`
	FileCount            int64                 `json:"file_count"`
	ByteCount            int64                 `json:"byte_count"`
	Backup               ledger.BackupManifest `json:"backup"`
	CreatedAt            time.Time             `json:"created_at"`
}

func selectedLedgerRelative(source, selected string) (string, error) {
	sourceIdentity, err := canonicalProfilePath(source)
	if err != nil {
		return "", fmt.Errorf("appdata: resolve source identity: %w", err)
	}
	path := filepath.Join(sourceIdentity, filepath.FromSlash(profileLedgerRelativePath))
	if selected != "" {
		if !filepath.IsAbs(selected) {
			return "", errors.New("appdata: selected source ledger path must be absolute")
		}
		path, err = canonicalProfilePath(selected)
		if err != nil {
			return "", fmt.Errorf("appdata: resolve selected ledger path: %w", err)
		}
	}
	rel, err := filepath.Rel(sourceIdentity, path)
	if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("appdata: selected source ledger is outside the explicit source root")
	}
	return filepath.ToSlash(filepath.Clean(rel)), nil
}

func writeLineage(stage, source, target, sourceLedgerRelative string, manifest treeManifest, backup ledger.BackupManifest, relocationRoots []string) (profileLineage, error) {
	var result profileLineage
	copyBytes := make([]byte, 16)
	if _, err := rand.Read(copyBytes); err != nil {
		return result, err
	}
	result = profileLineage{Version: 1, SourceRoot: source, TargetRoot: target,
		SourceLedgerRelative: sourceLedgerRelative, TargetLedgerRelative: sourceLedgerRelative,
		RelocationRoots: append([]string(nil), relocationRoots...),
		CopyID:          hex.EncodeToString(copyBytes), TreeSHA256: manifest.TreeSHA256,
		FileCount: manifest.FileCount, ByteCount: manifest.ByteCount, Backup: backup, CreatedAt: time.Now().UTC()}
	data, err := json.Marshal(result)
	if err != nil {
		return profileLineage{}, err
	}
	if len(data) > lineageMaxBytes || len(source) > 4096 || len(target) > 4096 {
		return profileLineage{}, errors.New("appdata: lineage provenance exceeds its bounded size")
	}
	path := filepath.Join(stage, lineageFilename)
	err = withWritableStageRoot(stage, func() error {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return fmt.Errorf("appdata: create lineage provenance: %w", err)
		}
		_, writeErr := file.Write(data)
		syncErr := file.Sync()
		closeErr := file.Close()
		if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
			return fmt.Errorf("appdata: persist lineage provenance: %w", err)
		}
		if err := syncDirectory(stage); err != nil {
			return fmt.Errorf("appdata: sync lineage directory: %w", err)
		}
		return nil
	})
	if err != nil {
		return profileLineage{}, err
	}
	return result, nil
}

func preservePriorLineage(stage, source, target string) error {
	lineagePath := filepath.Join(stage, lineageFilename)
	if _, err := os.Lstat(lineagePath); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return withWritableStageRoot(stage, func() error {
		for _, item := range []struct{ root, side string }{{source, "source"}, {target, "target"}} {
			original := filepath.Join(item.root, lineageFilename)
			info, err := os.Lstat(original)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			base := filepath.Join(stage, ".gormlin-adoption-conflicts", item.side, lineageFilename)
			if err := copyPriorLineage(stage, original, base, info); err != nil {
				return err
			}
		}
		return os.RemoveAll(lineagePath)
	})
}

func copyPriorLineage(stage, from, base string, info os.FileInfo) error {
	for suffix := 0; suffix < 100; suffix++ {
		to := base
		if suffix > 0 {
			to = fmt.Sprintf("%s.prior-%02d", base, suffix)
		}
		if _, err := os.Lstat(to); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := cloneNode(context.Background(), from, to, info); err != nil {
			return err
		}
		return nil
	}
	return errors.New("appdata: lineage conflict sidecar limit reached")
}

func recoverLineage(ctx context.Context, source, target, selected string) (Receipt, bool, error) {
	markerPath := filepath.Join(target, lineageFilename)
	info, err := os.Lstat(markerPath)
	if errors.Is(err, os.ErrNotExist) {
		return Receipt{Outcome: "target_initialized", SourceRoot: source, TargetRoot: target, RecoveryCause: "lineage_missing"}, false, nil
	}
	if err != nil {
		return Receipt{}, false, fmt.Errorf("appdata: inspect lineage provenance: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > lineageMaxBytes {
		return Receipt{}, false, errors.New("appdata: lineage provenance is malformed (type or size)")
	}
	file, err := os.Open(markerPath)
	if err != nil {
		return Receipt{}, false, fmt.Errorf("appdata: open lineage provenance: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(file, lineageMaxBytes+1))
	closeErr := file.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return Receipt{}, false, fmt.Errorf("appdata: read lineage provenance: %w", err)
	}
	var saved profileLineage
	if err := json.Unmarshal(data, &saved); err != nil || len(data) > lineageMaxBytes || saved.Version != 1 || saved.CopyID == "" || saved.Backup.LedgerIdentity == "" {
		return Receipt{}, false, errors.New("appdata: lineage provenance is malformed (schema)")
	}
	if !samePath(saved.SourceRoot, source) || !samePath(saved.TargetRoot, target) {
		return Receipt{Outcome: "target_initialized", SourceRoot: source, TargetRoot: target, RecoveryCause: "lineage_roots_mismatch"}, false, nil
	}
	selectedRelative, err := selectedLedgerRelative(source, selected)
	if err != nil {
		return Receipt{}, false, err
	}
	if filepath.ToSlash(filepath.Clean(saved.SourceLedgerRelative)) != selectedRelative ||
		filepath.ToSlash(filepath.Clean(saved.TargetLedgerRelative)) != selectedRelative || saved.Backup.IntegrityCheck != "ok" {
		return Receipt{Outcome: "target_initialized", SourceRoot: source, TargetRoot: target, RecoveryCause: "lineage_source_mismatch"}, false, nil
	}
	observed, err := observeLedger(ctx, filepath.Join(target, filepath.FromSlash(selectedRelative)), filepath.Dir(target))
	if err != nil {
		return Receipt{}, false, fmt.Errorf("appdata: observe published lineage ledger: %w", err)
	}
	if observed.LedgerIdentity != saved.Backup.LedgerIdentity {
		return Receipt{Outcome: "target_initialized", SourceRoot: source, TargetRoot: target, RecoveryCause: "ledger_identity_mismatch"}, false, nil
	}
	priorRoots, err := sourceProfileRelocationRoots(source, selectedRelative, &saved.Backup)
	if err != nil {
		return Receipt{}, false, err
	}
	backup := saved.Backup
	return Receipt{Outcome: "recovered_published_copy", SourceRoot: source, TargetRoot: target,
		TreeSHA256: saved.TreeSHA256, FileCount: saved.FileCount, ByteCount: saved.ByteCount,
		RelocationRoots: priorRoots,
		LedgerBackup:    &backup, CopyID: saved.CopyID,
		SourceLedgerRelative: selectedRelative, TargetLedgerRelative: selectedRelative,
		StartedAt: saved.CreatedAt, FinishedAt: saved.CreatedAt}, true, nil
}

func syncDirectory(path string) error {
	if os.PathSeparator == '\\' {
		return nil
	}
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func withWritableStageRoot(stage string, operation func() error) error {
	info, err := os.Stat(stage)
	if err != nil {
		return err
	}
	if err := os.Chmod(stage, 0o700); err != nil {
		return err
	}
	operationErr := operation()
	modeErr := os.Chmod(stage, info.Mode().Perm())
	return errors.Join(operationErr, modeErr)
}

func observeLedger(ctx context.Context, source, parent string) (ledger.BackupManifest, error) {
	var empty ledger.BackupManifest
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return empty, err
	}
	resolvedParent, err = filepath.Abs(resolvedParent)
	if err != nil {
		return empty, err
	}
	temp, err := os.MkdirTemp(resolvedParent, ".gormlin-lineage-check-*")
	if err != nil {
		return empty, err
	}
	defer removeOwnedStage(resolvedParent, temp)
	return ledger.BackupExistingReadOnly(ctx, source, filepath.Join(temp, "observe.sqlite"))
}
