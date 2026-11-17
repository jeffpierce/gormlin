package ownership

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) persist(before seam.BrowserOwnership, after *seam.BrowserOwnership, cause string) error {
	if _, err := a.epochContext(after.Revision); err != nil {
		return err
	}
	changedAt := time.Now().UTC()
	after.ChangedAt = &changedAt
	a.mu.RLock()
	eligible := a.eligibleAfter
	a.mu.RUnlock()
	// Acquiring/renewing a lease never rewrites the persistent manual latch.
	settings := before.AutoAcquire != after.AutoAcquire || cause == "new_requests_allowed" || cause == "native_or_receipt_failure" || strings.HasSuffix(cause, "_requested")
	var err error
	if settings {
		err = a.persistLatch(after.Revision, after.AutoAcquire, eligible, cause)
	}
	a.log.Info("browser ownership transition", "module", "browser", "target_id", a.target, "generation", a.generation,
		"revision", after.Revision, "from_state", before.State, "state", after.State, "cause", cause, "switch_written", settings && err == nil)
	if err != nil {
		return err
	}
	if _, err = a.epochContext(after.Revision); err != nil {
		return err
	}
	after.Cause = cause
	return nil
}

// persistStagedLatch commits the exact intent staged atomically with its
// in-memory publication, using the process-local writer fence.
func (a *Authority) persistStagedLatch(before seam.BrowserOwnership, after *seam.BrowserOwnership, cause string, intent latchIntent) error {
	changedAt := time.Now().UTC()
	after.ChangedAt = &changedAt
	err := a.commitLatch(intent, false)
	if err != nil && !errors.Is(err, errLatchStale) {
		a.wakeLatchWriter()
	}
	a.log.Info("browser ownership transition", "module", "browser", "target_id", a.target, "generation", a.generation,
		"revision", after.Revision, "from_state", before.State, "state", after.State, "cause", cause, "switch_written", err == nil)
	if err != nil {
		return err
	}
	if _, err = a.epochContext(after.Revision); err != nil {
		return err
	}
	after.Cause = cause
	return nil
}

func (a *Authority) fail(s seam.BrowserOwnership, cause error) error {
	a.mu.Lock()
	before := clone(a.state)
	if before.Revision != s.Revision {
		a.mu.Unlock()
		return revoked()
	}
	s = clone(a.state)
	s.Revision++
	changedAt := time.Now().UTC()
	s.ChangedAt = &changedAt
	s.State = "unavailable"
	s.AutoAcquire = false
	s.Resumable = false
	s.Cause = "native_or_receipt_failure"
	s.EffectUnobserved = true
	a.setLocked(s)
	intent := *a.newLatchLocked(s.Revision, false, a.eligibleAfter, "native_or_receipt_failure", false)
	a.mu.Unlock()
	a.notify()
	// Persist the safe off preference when possible; a settings failure cannot
	// turn the observed native failure into a successful ownership state.
	latchErr := a.persistStagedLatch(before, &s, "native_or_receipt_failure", intent)
	if latchErr == nil {
		a.publishIf(s, s.Revision)
	}
	a.log.Error("browser ownership unavailable", "module", "browser", "error", cause.Error(), "off_preference_saved", latchErr == nil)
	return fmt.Errorf("browser ownership unavailable: %w", cause)
}

func (a *Authority) nativeEpoch(ctx context.Context, revision uint64, label string) error {
	epoch, err := a.epochContext(revision)
	if err != nil {
		return err
	}
	nativeCtx, cancel := context.WithTimeout(epoch, 5*time.Second)
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	defer cancel()
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = a.native(nativeCtx, label); err != nil {
		return err
	}
	_, err = a.epochContext(revision)
	return err
}
