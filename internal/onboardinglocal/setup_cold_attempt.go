package onboardinglocal

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A cold attempt retains its exact owner and write evidence until synced and
// published under the original pin. The original identity never changes;
// outcome selection and busy are protected by m.mu and the projection epoch.
type setupColdAttempt struct {
	principal      seam.OpaqueID
	original       jobfiles.Job
	attempt        *setupPinnedAttempt
	phase          string
	commandID      string
	resourceID     string
	requestVersion string
	release        func()
	stateScope     *stateScopeLease
	busy           bool
	attempted      bool
}

func setupColdAttemptError(err error) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, jobfiles.ErrFinalizationBusy):
		return &Error{Cause: "setup_busy", Message: "The setup status is busy; retry saving it."}
	case errors.Is(err, jobfiles.ErrFinalizationChanged), errors.Is(err, jobfiles.ErrFinalizationClosed):
		return &Error{Cause: "target_mismatch", Message: "The setup job changed while its status was being confirmed."}
	default:
		return &Error{Cause: "persistence_unconfirmed", Message: "The exact setup status could not be confirmed; refresh and retry."}
	}
}

func (m *Manager) registerSetupColdAttempt(cold *setupColdAttempt) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if (m.closed && cold.phase != "outcome") || m.setupColdAttempts[cold.original.ID] != nil {
		return &Error{Cause: "setup_busy", Message: "The setup job already has an unresolved operation."}
	}
	if m.setupColdAttempts == nil {
		m.setupColdAttempts = make(map[string]*setupColdAttempt)
	}
	cold.busy = true
	m.setupColdAttempts[cold.original.ID] = cold
	m.bumpSetupProjection()
	return nil
}

// No I/O or callbacks may occur under the finalization guard.
func (m *Manager) finalizeSetupColdAttempt(ctx context.Context, cold *setupColdAttempt) error {
	store, err := m.readSetupJobStore()
	if err != nil {
		return err
	}
	guard, err := prepareSetupWriteGuard(ctx, store, cold.attempt)
	if err != nil {
		return err
	}
	defer guard.close()
	m.mu.Lock()
	if m.setupColdAttempts[cold.original.ID] != cold || !cold.attempt.store.SameAuthority(m.setupJobs) {
		m.mu.Unlock()
		return errors.New("setup attempt owner changed")
	}
	cleanupMarker, err := guard.publish(ctx, func() func() {
		delete(m.setupColdAttempts, cold.original.ID)
		m.bumpSetupProjection()
		return func() {
			m.setupColdAttempts[cold.original.ID] = cold
			m.bumpSetupProjection()
		}
	})
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if cleanupMarker != nil {
		cleanupMarker()
	}
	m.finishSetupAuxPin(cold.attempt)
	return nil
}

func (m *Manager) leaveSetupColdAttempt(cold *setupColdAttempt) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.setupColdAttempts[cold.original.ID] == cold {
		cold.busy = false
		m.bumpSetupProjection()
		// Mark before releasing the lock: once busy is false another retry
		// may finish and release this same scope. Mark is atomic and never
		// invokes the state sink while the Manager lock is held.
		m.changedCold(cold)
	}
}

func (m *Manager) abandonSetupColdAttempt(cold *setupColdAttempt) {
	m.mu.Lock()
	if m.setupColdAttempts[cold.original.ID] == cold {
		delete(m.setupColdAttempts, cold.original.ID)
		m.bumpSetupProjection()
	}
	m.mu.Unlock()
	m.finishSetupAuxPin(cold.attempt)
	if cold.release != nil {
		cold.release()
	}
}

func (m *Manager) retrySetupColdAttempt(ctx context.Context, principal seam.OpaqueID, jobID, expectedVersion string) (bool, seam.LocalModelSetupJob, error) {
	m.mu.Lock()
	cold := m.setupColdAttempts[jobID]
	if cold == nil {
		m.mu.Unlock()
		return false, seam.LocalModelSetupJob{}, nil
	}
	if cold.principal != principal {
		m.mu.Unlock()
		return true, seam.LocalModelSetupJob{}, unavailableSetupJob()
	}
	if setupJobVersion(cold.original) != expectedVersion {
		m.mu.Unlock()
		return true, seam.LocalModelSetupJob{}, &Error{Cause: "target_mismatch", Message: "The setup job changed. Refresh before retrying."}
	}
	if cold.busy {
		m.mu.Unlock()
		return true, seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "Gormlin is checking the setup status. Try again shortly."}
	}
	cold.busy = true
	needsWrite := !cold.attempted
	if needsWrite {
		// A panic before the writer reports whether it entered I/O must never
		// make a later retry submit the same uncertain replacement again.
		cold.attempted = true
	}
	m.bumpSetupProjection()
	m.mu.Unlock()
	// This action owns the notification lease while the attempt is busy. On
	// an unresolved result ownership passes back to the retained cold record
	// before busy is cleared, so a retry cannot race the previous action's
	// deferred release.
	scopeOwned := true
	defer func() {
		if scopeOwned {
			m.finishColdScope(cold.stateScope)
		}
	}()
	defer m.retainSetupColdOnPanic(cold, &scopeOwned)
	m.notifySetupColdAttempt(cold)
	if needsWrite {
		matched, attempted, writeErr := cold.attempt.write(ctx, cold.original)
		notifyErr := cold.attempt.notifyOnce()
		m.mu.Lock()
		cold.attempted = attempted
		m.mu.Unlock()
		if writeErr != nil || notifyErr != nil || !matched {
			scopeOwned = false
			m.leaveSetupColdAttempt(cold)
			if writeErr == nil {
				writeErr = notifyErr
			}
			return true, seam.LocalModelSetupJob{}, setupColdAttemptError(writeErr)
		}
	}
	if err := m.finalizeSetupColdAttempt(ctx, cold); err != nil {
		scopeOwned = false
		m.leaveSetupColdAttempt(cold)
		return true, seam.LocalModelSetupJob{}, setupColdAttemptError(err)
	}
	if cold.release != nil {
		cold.release()
	}
	m.notifySetupColdAttempt(cold)
	view, err := m.ReadSetupJob(context.Background(), principal, jobID)
	if err != nil {
		return true, seam.LocalModelSetupJob{}, err
	}
	return true, setupJobWire(view), nil
}

func (m *Manager) notifySetupColdAttempt(cold *setupColdAttempt) {
	m.changedCold(cold)
}

// changedCold marks the scope reserved before the first write or effect.
func (m *Manager) changedCold(cold *setupColdAttempt) {
	m.bumpSetupProjection()
	if cold == nil || cold.stateScope == nil || !cold.stateScope.Mark() {
		panic("onboarding: cold setup notification scope unavailable")
	}
}

// Publish one final refresh before the current owner releases its lease.
func (m *Manager) finishColdScope(scope *stateScopeLease) {
	if scope == nil {
		return
	}
	m.bumpSetupProjection()
	if !scope.Mark() {
		panic("onboarding: cold setup notification scope already released")
	}
	scope.Release()
}
