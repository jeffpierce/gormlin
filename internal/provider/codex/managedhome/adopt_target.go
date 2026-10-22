package managedhome

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A previously deferred adoption can retry while the current directory has no
// native data. Preserve its entire metadata-only directory; never overwrite or
// merge current sessions. Caller already owns the account and selected v1 lock.
func (m *Manager) parkUnusedCurrent(ctx context.Context, current seam.NativeHomeAffinity) (string, io.Closer, error) {
	target := filepath.Join(m.root, current.HomeID)
	if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
		return "", nil, nil
	} else if err != nil {
		return "", nil, err
	}
	if err := secureDirectory(target, false); err != nil {
		return "", nil, err
	}
	lock, err := openExclusive(filepath.Join(target, lockName))
	if err != nil {
		return "", nil, resourceRetry("current_home_lock_unavailable", err)
	}
	keep := false
	defer func() {
		if !keep {
			_ = lock.Close()
		}
	}()
	home := &Home{manager: m, affinity: current, manifestAffinity: current, path: target}
	if err := home.checkManifest(false); err != nil {
		return "", nil, err
	}
	marker, present, err := readMarker(target, current.HomeID)
	if err == nil && present {
		err = reconcileLease(ctx, home, marker)
	}
	if err != nil {
		return "", nil, err
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return "", nil, err
	}
	for _, entry := range entries {
		if entry.Name() != manifestName && entry.Name() != lockName {
			return "", nil, resourceFailure("current_native_data_preserved")
		}
	}
	nonce, err := newNonce()
	if err != nil {
		return "", nil, err
	}
	parked := filepath.Join(m.root, ".gormlin-unused-home-"+current.HomeID+"-"+nonce)
	if err := checkedHomeMove(m.root, target, parked); err != nil {
		return "", nil, err
	}
	if err := renameHomeDirectory(m.root, target, parked); err != nil {
		return "", nil, err
	}
	keep = true
	m.logAdoption(current, filepath.Base(parked), "unused_home_preserved", "")
	return parked, lock, nil
}
