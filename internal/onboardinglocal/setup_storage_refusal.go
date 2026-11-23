package onboardinglocal

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// setupStorageRefused answers a setup call that could not reach its jobs
// storage, and logs the real cause where it happened: the caller is told only
// that storage could not be confirmed.
func (m *Manager) setupStorageRefused(step string, cause error) error {
	m.log.Warn("onboarding setup could not reach job storage", "module", "onboarding.local", "step", step,
		"cause_type", "setup_storage_unavailable", "error", errText(cause))
	return unavailableSetupStorage()
}

// setupJobsBusyWait is how long a setup start waits for a jobs write of
// another job to leave the store before it takes its place.
const setupJobsBusyWait = 5 * time.Second

// waitJobsBusy retries a jobs operation that answers "busy" because another
// job's write holds the store for a moment. The operation is never repeated
// after any other answer.
func waitJobsBusy[T any](ctx context.Context, m *Manager, step string, op func() (T, error)) (T, error) {
	deadline := time.Now().Add(setupJobsBusyWait)
	for waits := 0; ; waits++ {
		value, err := op()
		if !errors.Is(err, jobfiles.ErrFinalizationBusy) || time.Now().After(deadline) {
			if waits != 0 {
				m.log.Info("onboarding setup waited for the jobs store", "module", "onboarding.local", "step", step, "waits", waits, "ok", err == nil)
			}
			return value, err
		}
		select {
		case <-ctx.Done():
			return value, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}
