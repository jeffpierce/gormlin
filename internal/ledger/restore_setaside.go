package ledger

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ReplacedDir is the folder a restore sets replaced ledger files aside in.
func ReplacedDir(ledgerPath string) string {
	return filepath.Join(filepath.Dir(filepath.Clean(ledgerPath)), ReplacedDirName)
}

// SetAsidePrefix is the file-name prefix of set-aside ledger files carrying
// label, for one ledger path.
func SetAsidePrefix(ledgerPath, label string) string {
	if label == "" {
		label = "replaced"
	}
	base := strings.TrimSuffix(filepath.Base(ledgerPath), filepath.Ext(ledgerPath))
	return base + "-" + label + "-"
}

// setAsideLedger moves the ledger file and any SQLite sidecars into the
// replaced folder together, so a WAL never separates from its database.
func setAsideLedger(target, label, stamp string) (string, error) {
	dir := ReplacedDir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	retained := filepath.Join(dir, SetAsidePrefix(target, label)+stamp+filepath.Ext(target))
	if err := os.Rename(target, retained); err != nil {
		return "", err
	}
	for _, suffix := range restoreSidecars {
		if _, err := os.Stat(target + suffix); err != nil {
			continue
		}
		if err := os.Rename(target+suffix, retained+suffix); err != nil {
			return retained, errors.Join(err, restoreSetAside(retained, target))
		}
	}
	return retained, nil
}

// restoreSetAside puts a set-aside ledger back after a failed activation.
func restoreSetAside(retained, target string) error {
	if retained == "" {
		return nil
	}
	var failures []error
	if err := os.Rename(retained, target); err != nil {
		failures = append(failures, fmt.Errorf("put the original ledger back from %q: %w", retained, err))
	}
	for _, suffix := range restoreSidecars {
		if _, err := os.Stat(retained + suffix); err == nil {
			if err := os.Rename(retained+suffix, target+suffix); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

// PruneSetAside keeps the newest keep ledger files in dir whose name starts
// with prefix (with their sidecars) and removes the older ones. Boot uses it
// only for the partly upgraded files its automatic restores set aside: the
// same failed upgrade retried on every launch would otherwise add a full
// ledger-sized file each time. Every removal is receipted.
func PruneSetAside(dir, prefix string, keep int, log *slog.Logger) ([]string, error) {
	if log == nil {
		log = slog.Default()
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasPrefix(name, prefix) && !hasSidecarSuffix(name) {
			names = append(names, name)
		}
	}
	// The UTC stamp after the prefix sorts by time.
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	var removed []string
	var failures []error
	for i, name := range names {
		if i < keep {
			continue
		}
		path := filepath.Join(dir, name)
		var size int64
		if info, statErr := os.Stat(path); statErr == nil {
			size = info.Size()
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warn("ledger set-aside retention could not remove an older partly upgraded file", "module", "ledger", "path", path, "cause", err.Error())
			failures = append(failures, err)
			continue
		}
		for _, suffix := range restoreSidecars {
			_ = os.Remove(path + suffix)
		}
		removed = append(removed, path)
		log.Info("ledger set-aside retention receipt", "module", "ledger", "receipt", true, "removed", path, "bytes", size,
			"kept", keep, "prefix", prefix, "reason", "an equivalent newer partly upgraded file from the same failed upgrade is kept")
	}
	return removed, errors.Join(failures...)
}

func hasSidecarSuffix(name string) bool {
	for _, suffix := range restoreSidecars {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// FolderFootprint totals the regular files under dir (missing is zero).
func FolderFootprint(dir string) (files int, bytes int64, err error) {
	err = filepath.WalkDir(dir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if entry.Type().IsRegular() {
			if info, infoErr := entry.Info(); infoErr == nil {
				files++
				bytes += info.Size()
			}
		}
		return nil
	})
	return files, bytes, err
}
