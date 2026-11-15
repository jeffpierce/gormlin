package managedhome

import (
	"context"
	"io"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Coordinate metadata moves with every v1/v2 prepare and lease acquisition.
// It is held through final home validation and durable lease capture, but
// never retained for a process. The selected home lock then owns that lifetime.
func (m *Manager) lockPreparation(ctx context.Context, affinity seam.NativeHomeAffinity) (io.Closer, error) {
	current, err := seam.NewCodexAccountHomeAffinity(affinity.AccountID)
	if err != nil {
		return nil, resourceFailure("home_account_invalid")
	}
	started := time.Now()
	warned := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lock, err := openExclusive(filepath.Join(m.root, ".gormlin-account-"+current.HomeID+".lock"))
		if err == nil {
			return lock, nil
		}
		if !retryablePreparationLock(err) {
			return nil, resourceRetry("home_prepare_lock_unavailable", err)
		}
		if !warned && time.Since(started) >= 500*time.Millisecond {
			m.log.Info("managed home metadata ownership waiting", "account_id", affinity.AccountID, "home_id", current.HomeID, "cause", "home_prepare_lock_busy", "receipt", true)
			warned = true
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}
