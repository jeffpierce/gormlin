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
		return "", nil, resourceCause("current_home_path_unavailable", err)
	}
	home := &Home{manager: m, affinity: current, manifestAffinity: current, path: target}
	lock, err := m.lockInitializedHome(ctx, home, true, nil)
	if err != nil {
		return "", nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = lock.Close()
		}
	}()
	marker, present, err := readMarker(target, current.HomeID)
	if err == nil && present {
		err = reconcileLease(ctx, home, marker)
	}
	if err != nil {
		return "", nil, err
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return "", nil, resourceCause("home_contents_unavailable", err)
	}
	for _, entry := range entries {
		if entry.Name() != manifestName && entry.Name() != lockName {
			return "", nil, resourceFailure("current_native_data_preserved")
		}
	}
	nonce, err := newNonce()
	if err != nil {
		return "", nil, resourceRetry("adoption_nonce_unavailable", err)
	}
	parked := filepath.Join(m.root, ".gormlin-unused-home-"+current.HomeID+"-"+nonce)
	if err := checkedHomeMove(m.root, target, parked); err != nil {
		return "", nil, err
	}
	if err := renameHomeDirectory(m.root, target, parked); err != nil {
		return "", nil, resourceRetry("adoption_rename_unavailable", err)
	}
	keep = true
	m.logAdoption(current, filepath.Base(parked), "unused_home_preserved", "")
	return parked, lock, nil
}
