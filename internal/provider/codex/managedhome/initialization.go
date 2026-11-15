package managedhome

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// The caller owns the account preparation lock. Existing home locks are never
// released for publication; only a never-published stage has its lock closed.
func (m *Manager) lockInitializedHome(ctx context.Context, h *Home, create bool, alias []byte) (result io.Closer, err error) {
	phase := "inspect"
	defer func() {
		if err != nil {
			m.logInitialization(h, phase, "preserved", err)
		}
	}()
	if err = contextErr(ctx); err != nil {
		return nil, err
	}
	if _, err = os.Lstat(h.path); errors.Is(err, os.ErrNotExist) {
		if !create {
			return nil, resourceFailure("home_missing")
		}
		phase = "publish_home"
		if err = m.publishNewHome(ctx, h, alias); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, resourceCause("home_path_unavailable", err)
	}
	if err = nativeHomeDirectory(h.path); err != nil {
		return nil, err
	}
	missing, err := manifestMissing(h.path)
	if err != nil {
		return nil, err
	}
	if missing {
		if !create || h.affinity.LayoutVersion != 2 || h.manifestAffinity != h.affinity || h.path != filepath.Join(m.root, h.affinity.HomeID) {
			return nil, resourceFailure("manifest_missing")
		}
		// Inspect before opening a new lock so unknown directories remain intact.
		if err = emptyInitializationCandidate(h.path, nil); err != nil {
			return nil, err
		}
	} else {
		// A malformed/conflicting manifest cannot justify even creating a new
		// coordination file in that directory. Revalidate again under the lock.
		found, readErr := h.inspectManifest()
		if readErr != nil {
			return nil, readErr
		}
		if !h.manifestCompatible(found) {
			return nil, resourceFailure("manifest_conflict")
		}
	}
	phase = "lock_home"
	lock, err := openExclusive(filepath.Join(h.path, lockName))
	if err != nil {
		return nil, resourceRetry("home_lock_unavailable", err)
	}
	keep := false
	defer func() {
		if !keep {
			_ = lock.Close()
		}
	}()
	if err = contextErr(ctx); err != nil {
		return nil, err
	}
	missing, err = manifestMissing(h.path)
	if err != nil {
		return nil, err
	}
	if missing {
		phase = "recover_empty_home"
		if !create || h.affinity.LayoutVersion != 2 || h.manifestAffinity != h.affinity || h.path != filepath.Join(m.root, h.affinity.HomeID) {
			return nil, resourceFailure("manifest_missing")
		}
		if err = emptyInitializationCandidate(h.path, lock); err != nil {
			return nil, err
		}
		if err = m.publishHomeMetadata(ctx, h, manifestName, nil); err != nil {
			return nil, err
		}
		m.logInitialization(h, phase, "initialized", nil)
	}
	phase = "validate_home"
	if err = h.checkManifest(); err != nil {
		return nil, err
	}
	phase = "confirm_publication"
	if err = h.confirmPublication(); err != nil {
		return nil, err
	}
	if err = contextErr(ctx); err != nil {
		return nil, err
	}
	keep = true
	return lock, nil
}

func manifestMissing(path string) (bool, error) {
	_, err := os.Lstat(filepath.Join(path, manifestName))
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, resourceCause("manifest_unavailable", err)
	}
	return false, nil
}

// Do not change trusted operator-root handling: this check is for a managed
// leaf only, never the configurable root or its ancestors.
func nativeHomeDirectory(path string) error {
	if err := secureEntry(path); err != nil {
		return resourceCause("home_path_unsafe", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return resourceCause("home_path_unavailable", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return resourceFailure("home_path_unsafe")
	}
	return nil
}

func emptyInitializationCandidate(path string, lock io.Closer) error {
	if err := nativeHomeDirectory(path); err != nil {
		return err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return resourceCause("home_contents_unavailable", err)
	}
	for _, entry := range entries {
		if entry.Name() != lockName {
			return resourceFailure("manifest_missing_contents_preserved")
		}
		if lock != nil {
			if err := emptyCoordinationLock(lock); err != nil {
				return err
			}
			continue
		}
		lockPath := filepath.Join(path, lockName)
		if err := secureEntry(lockPath); err != nil {
			return resourceCause("manifest_missing_lock_unsafe", err)
		}
		info, err := os.Lstat(lockPath)
		if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
			return resourceCause("manifest_missing_lock_unsafe", err)
		}
	}
	if lock != nil && len(entries) != 1 {
		return resourceFailure("manifest_missing_lock_changed")
	}
	return nil
}
