package onboardinglocal

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// retainedStampForRead takes the jobs stamp a setup read or page starts from.
// A Jobs write in progress (a setup saving its own status, or any other job)
// holds the store; the read waits for that holder, as its scan of the same
// store does, rather than reporting setup storage as unavailable. An
// unconfirmed write and a closed store are still returned to the caller.
// The read holds no setup lock or pin while it waits.
func (m *Manager) retainedStampForRead(ctx context.Context, store *jobfiles.Store, operationID string) (jobfiles.RetainedStamp, error) {
	started := time.Now()
	waits := 0
	for {
		stamp, err := store.TryRetainedStamp(ctx)
		if !errors.Is(err, jobfiles.ErrFinalizationBusy) {
			if waits != 0 {
				m.log.Debug("onboarding setup read waited for a jobs write to finish", "module", "onboarding.local", "operation_id", operationID,
					"waits", waits, "waited_ms", time.Since(started).Milliseconds(), "ok", err == nil)
			}
			return stamp, err
		}
		waits++
		// RetainedStamp takes the same lifecycle and store mutexes and
		// returns once the current holder has released them.
		store.RetainedStamp()
	}
}
