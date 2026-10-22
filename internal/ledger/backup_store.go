package ledger

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BackupDirName is the folder beside the ledger file that holds verified
// VACUUM INTO copies and their manifests.
const BackupDirName = "backups"

// PreMigrationBackupPrefix names the copies boot takes before it upgrades an
// existing ledger's schema.
const PreMigrationBackupPrefix = "pre-migration-"

// BackupDir is the backup folder for one ledger path.
func BackupDir(ledgerPath string) string {
	return filepath.Join(filepath.Dir(filepath.Clean(ledgerPath)), BackupDirName)
}

// PreMigrationBackupName is stable and sortable: it names the schema it was
// taken at, the version the upgrade was heading for, and the UTC instant.
func PreMigrationBackupName(from, target int, at time.Time) string {
	return fmt.Sprintf("%sv%d-to-v%d-%s.db", PreMigrationBackupPrefix, from, target, at.UTC().Format("20060102T150405Z"))
}

// BackupEntry is one backup file found in a backup folder.
type BackupEntry struct {
	Path        string          `json:"path"`
	Name        string          `json:"name"`
	Bytes       int64           `json:"bytes"`
	ModifiedAt  time.Time       `json:"modified_at"`
	Manifest    *BackupManifest `json:"manifest,omitempty"`
	ManifestErr string          `json:"manifest_error,omitempty"`
}

// TakenAt is the manifest finish time, or the file time when no manifest
// could be read.
func (e BackupEntry) TakenAt() time.Time {
	if e.Manifest != nil && !e.Manifest.FinishedAt.IsZero() {
		return e.Manifest.FinishedAt
	}
	return e.ModifiedAt
}

// ListBackups returns the backups in dir, newest first. A missing folder is
// an empty list, not an error.
func ListBackups(dir string) ([]BackupEntry, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ledger: list backups in %q: %w", dir, err)
	}
	out := make([]BackupEntry, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".db") {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil || !info.Mode().IsRegular() {
			continue
		}
		item := BackupEntry{Path: filepath.Join(dir, name), Name: name, Bytes: info.Size(), ModifiedAt: info.ModTime().UTC()}
		manifest, readErr := readBackupManifest(item.Path + ".manifest.json")
		if readErr != nil {
			item.ManifestErr = readErr.Error()
		} else {
			item.Manifest = &manifest
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TakenAt().After(out[j].TakenAt()) })
	return out, nil
}

func readBackupManifest(path string) (BackupManifest, error) {
	var manifest BackupManifest
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return manifest, errors.New("manifest missing")
		}
		return manifest, fmt.Errorf("manifest unreadable: %w", err)
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return manifest, fmt.Errorf("manifest malformed: %w", err)
	}
	if manifest.LedgerIdentity == "" || manifest.ContentDigest == "" {
		return manifest, errors.New("manifest incomplete")
	}
	return manifest, nil
}

// PruneBackups keeps the newest keep backups whose name starts with prefix
// and removes the older ones with their manifests. Every removal is
// receipted; a removal failure is returned and leaves the file in place.
func PruneBackups(dir, prefix string, keep int, log *slog.Logger) ([]string, error) {
	if log == nil {
		log = slog.Default()
	}
	if keep < 1 {
		return nil, errors.New("ledger: backup retention must keep at least one copy")
	}
	all, err := ListBackups(dir)
	if err != nil {
		return nil, err
	}
	var removed []string
	var failures []error
	kept := 0
	for _, entry := range all {
		if !strings.HasPrefix(entry.Name, prefix) {
			continue
		}
		if kept < keep {
			kept++
			continue
		}
		if err := os.Remove(entry.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warn("ledger backup retention could not remove an old copy", "module", "ledger",
				"path", entry.Path, "cause", err.Error())
			failures = append(failures, err)
			continue
		}
		_ = os.Remove(entry.Path + ".manifest.json")
		removed = append(removed, entry.Path)
		log.Info("ledger backup retention receipt", "module", "ledger", "receipt", true,
			"removed", entry.Path, "bytes", entry.Bytes, "taken_at", entry.TakenAt(), "kept", keep, "prefix", prefix)
	}
	return removed, errors.Join(failures...)
}
