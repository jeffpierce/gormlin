package palace

// backup.go - the Store's seam.PalaceBackupService. A backup is a copy of the Palace
// data directory: every file under it (snapshots, journals, the catalog) except the
// backups/ directory itself and rebuildable similarity temporary data, copied
// while the Store lock is held so no write is half-applied in the copy. The copy is built in a .partial directory and renamed
// into place, so a backup directory that exists is a complete one.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const backupDirName = "backups"

// checkpointTmpSuffix ends the off-lock checkpoint's temp file (journal_checkpoint_offlock.go).
// One left by a crash is snapshot-sized garbage, never Palace data, so a backup skips it.
const checkpointTmpSuffix = ".gob.checkpoint.tmp"

// similarityTemporaryDirName is reserved for rebuildable process-owned data,
// not Palace records. Only this exact root-relative directory is excluded.
const similarityTemporaryDirName = ".gormlin-similarity-tmp"

var _ seam.PalaceBackupService = (*Store)(nil)

// Backup copies the Palace data directory into backups/<UTC stamp>/.
func (s *Store) Backup(ctx context.Context) (seam.PalaceBackupResult, error) {
	started := time.Now()
	writer := s.writerStamp(ctx, "Backup")
	if err := ctx.Err(); err != nil {
		return seam.PalaceBackupResult{}, err
	}
	hold := s.lockFor("backup", "") // timed, so the store lock watch sees a backup hold (gormlin_bugs:580)
	defer hold.unlock()
	stamp := started.UTC().Format("20060102T150405.000Z")
	final := filepath.Join(s.dir, backupDirName, stamp)
	partial := final + ".partial"
	if _, err := os.Stat(final); err == nil {
		return seam.PalaceBackupResult{}, fmt.Errorf("palace backup: %s already exists", final)
	}
	if err := os.RemoveAll(partial); err != nil {
		return seam.PalaceBackupResult{}, fmt.Errorf("palace backup: clear leftover %s: %w", partial, err)
	}
	files, bytes, err := s.copyDataRootLocked(ctx, partial)
	if err == nil {
		err = os.Rename(partial, final)
	}
	if err != nil {
		_ = os.RemoveAll(partial)
		s.log.Error("palace backup failed", "module", "palace.backup", "effect", "no backup was produced", "target", final, "files", files,
			"writer_kind", writer.Kind, "operation_id", writer.OperationID, "error", err)
		return seam.PalaceBackupResult{}, fmt.Errorf("palace backup: %w", err)
	}
	s.log.Info("palace backup", "module", "palace.backup", "target", final, "files", files, "bytes", bytes,
		"writer_kind", writer.Kind, "operation_id", writer.OperationID, "elapsed_ms", time.Since(started).Milliseconds())
	return seam.PalaceBackupResult{Path: final, Files: files, Bytes: bytes, SavedAt: time.Now().UTC().Format(time.RFC3339Nano)}, nil
}

// BackupDatabases lists the catalogued databases, which is what a backup copies.
func (s *Store) BackupDatabases(_ context.Context) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.catalog))
	for name := range s.catalog {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func (s *Store) copyDataRootLocked(ctx context.Context, target string) (int, int64, error) {
	var files int
	var total int64
	err := filepath.WalkDir(s.dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(s.dir, path)
		if err != nil {
			return err
		}
		if entry.IsDir() && rel == backupDirName {
			return filepath.SkipDir
		}
		if rel == similarityTemporaryDirName {
			if !entry.IsDir() {
				return fmt.Errorf("%s is not a similarity temporary directory", path)
			}
			return filepath.SkipDir
		}
		dst := filepath.Join(target, rel)
		if entry.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if strings.HasSuffix(entry.Name(), checkpointTmpSuffix) {
			size := int64(-1)
			if info, infoErr := entry.Info(); infoErr == nil {
				size = info.Size()
			} else {
				s.log.Debug("palace backup could not stat a skipped checkpoint temp file", "module", "palace.backup", "file", rel, "error", infoErr)
			}
			s.log.Debug("palace backup skipped a checkpoint temp file", "module", "palace.backup", "file", rel, "bytes", size,
				"effect", "a half-written checkpoint is not part of the backup")
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
		n, err := copyFileSynced(path, dst)
		files++
		total += n
		return err
	})
	return files, total, err
}

func copyFileSynced(src, dst string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(out, in)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	if closeErr := out.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return n, errors.Join(fmt.Errorf("copy %s", src), copyErr)
	}
	return n, nil
}
