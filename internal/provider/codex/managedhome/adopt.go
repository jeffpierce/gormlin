package managedhome

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"syscall"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type legacyHome struct {
	affinity seam.NativeHomeAffinity
	path     string
	modified time.Time
}

func decodeManifest(data []byte) (seam.NativeHomeAffinity, error) {
	var found seam.NativeHomeAffinity
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&found) != nil || decoder.Decode(&struct{}{}) != io.EOF || found.Validate() != nil {
		return found, resourceFailure("manifest_conflict")
	}
	return found, nil
}

// A v1 receipt still names its exact historical affinity after the directory
// moves. OpenExisting resolves only the same account's v2 disk manifest; the
// returned Home retains the receipt identity for historical recovery checks.
func (m *Manager) legacyExistingPath(legacy seam.NativeHomeAffinity) (string, seam.NativeHomeAffinity) {
	original := filepath.Join(m.root, legacy.HomeID)
	if _, err := os.Lstat(original); !errors.Is(err, os.ErrNotExist) {
		return original, legacy
	}
	current, err := seam.NewCodexAccountHomeAffinity(legacy.AccountID)
	if err != nil {
		return original, legacy
	}
	currentPath := filepath.Join(m.root, current.HomeID)
	data, err := boundedRead(filepath.Join(currentPath, manifestName), maxManifestBytes)
	if err != nil {
		return original, legacy
	}
	found, err := decodeManifest(data)
	if err != nil || found != current {
		return original, legacy
	}
	m.log.Info("managed historical home resolved", "receipt", true, "account_id", legacy.AccountID, "saved_home_id", legacy.HomeID, "actual_home_id", current.HomeID)
	return currentPath, current
}

// adoptLegacy runs under the account preparation lock. It moves the most
// recently modified exact v1 home under that home's actual OS lock. A busy or
// unreadable old home is preserved and a fresh current home may serve imports.
func (m *Manager) adoptLegacy(ctx context.Context, current seam.NativeHomeAffinity) {
	target := filepath.Join(m.root, current.HomeID)

	if path, _, err := m.currentStoragePath(current); err == nil && path != target {
		return
	}
	entries, err := os.ReadDir(m.root)
	if err != nil {
		m.logAdoption(current, "", "adopt_deferred", "legacy_scan_unavailable")
		return
	}
	var homes []legacyHome
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		path := filepath.Join(m.root, entry.Name())
		if secureDirectory(path, false) != nil {
			continue
		}
		data, err := boundedRead(filepath.Join(path, manifestName), maxManifestBytes)
		if err != nil {
			continue
		}
		affinity, err := decodeManifest(data)
		if err != nil || affinity.LayoutVersion != 1 || affinity.AccountID != current.AccountID || affinity.Namespace != current.Namespace || affinity.HomeID != entry.Name() {
			continue
		}
		info, err := os.Stat(filepath.Join(path, manifestName))
		if err != nil {
			continue
		}
		homes = append(homes, legacyHome{affinity, path, info.ModTime()})
	}
	sort.Slice(homes, func(i, j int) bool {
		if !homes[i].modified.Equal(homes[j].modified) {
			return homes[i].modified.After(homes[j].modified)
		}
		return homes[i].affinity.HomeID < homes[j].affinity.HomeID
	})
	if len(homes) == 0 {
		return
	}
	for _, old := range homes[1:] {
		m.logAdoption(current, old.affinity.HomeID, "legacy_home_left", "")
	}
	old := homes[0]
	lock, err := openExclusive(filepath.Join(old.path, lockName))
	if err != nil {
		m.logAdoption(current, old.affinity.HomeID, "adopt_deferred", "home_lock_unavailable")
		return
	}
	defer lock.Close()
	home := &Home{manager: m, affinity: old.affinity, manifestAffinity: old.affinity, path: old.path}
	if err := home.checkManifest(false); err != nil {
		m.logAdoption(current, old.affinity.HomeID, "adopt_deferred", "legacy_manifest_unavailable")
		return
	}
	marker, present, err := readMarker(old.path, old.affinity.HomeID)
	if err == nil && present {
		err = reconcileLease(ctx, home, marker)
	}
	if err != nil {
		m.logAdoption(current, old.affinity.HomeID, "adopt_deferred", "legacy_lease_cleanup_pending")
		return
	}
	if ctx.Err() != nil {
		return
	}
	if runtime.GOOS == "windows" {
		if err := m.aliasLegacy(current, old); err != nil {
			m.logAdoption(current, old.affinity.HomeID, "adopt_deferred", "current_home_preserved", err)
		}
		return
	}
	parked, targetLock, err := m.parkUnusedCurrent(ctx, current)
	if err != nil {
		m.logAdoption(current, old.affinity.HomeID, "adopt_deferred", "current_home_preserved", err)
		return
	}
	if targetLock != nil {
		defer targetLock.Close()
	}
	if err := checkedHomeMove(m.root, old.path, target); err != nil {
		m.logAdoption(current, old.affinity.HomeID, "adopt_deferred", "adoption_path_invalid", err)
		return
	}
	if err := renameHomeDirectory(m.root, old.path, target); err != nil {
		if parked != "" {
			restoreErr := renameHomeDirectory(m.root, parked, target)
			if restoreErr != nil {
				err = errors.Join(err, restoreErr)
			}
		}
		m.logAdoption(current, old.affinity.HomeID, "adopt_deferred", "legacy_rename_unavailable", err)
		return
	}
	if err := atomicWrite(filepath.Join(target, manifestName), manifestBytes(current), true); err != nil {
		// Next Prepare repairs the v1 manifest at this same v2 directory under
		// its lock. The renamed sessions are preserved even after interruption.
		m.logAdoption(current, old.affinity.HomeID, "adopt_deferred", "adoption_manifest_unavailable")
		return
	}
	if runtime.GOOS != "windows" {
		if dir, err := os.Open(m.root); err == nil {
			err = dir.Sync()
			_ = dir.Close()
			if err != nil {
				m.logAdoption(current, old.affinity.HomeID, "adopt_deferred", "adoption_sync_pending")
				return
			}
		}
	}
	m.logAdoption(current, old.affinity.HomeID, "adopted", "")
}

func (m *Manager) logAdoption(current seam.NativeHomeAffinity, old, event, cause string, failures ...error) {
	var errno syscall.Errno
	if len(failures) > 0 {
		_ = errors.As(failures[0], &errno)
	}
	if event == "adopt_deferred" {
		m.log.Warn("managed native home adoption", "receipt", true, "account_id", current.AccountID, "from_home_id", old, "to_home_id", current.HomeID, "event", event, "cause", cause, "errno", int(errno), "effect", "native home adoption postponed; the old home stays in use")
	} else {
		m.log.Info("managed native home adoption", "receipt", true, "account_id", current.AccountID, "from_home_id", old, "to_home_id", current.HomeID, "event", event, "cause", cause, "errno", int(errno))
	}
}
