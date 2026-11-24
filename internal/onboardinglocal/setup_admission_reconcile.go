package onboardinglocal

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// retryUncertainSetupAdmission confirms only the frozen attempted envelope.
// Even a successful reconciliation never starts the original setup effect.
func (m *Manager) retryUncertainSetupAdmission(ctx context.Context, principal seam.OpaqueID, jobID, expectedVersion string, prepared jobfiles.Job) (seam.LocalModelSetupJob, error) {
	if expectedVersion != setupJobVersion(prepared) {
		return seam.LocalModelSetupJob{}, &Error{Cause: "target_mismatch", Message: "The setup admission changed. Refresh before retrying."}
	}
	m.mu.Lock()
	op := m.ops[jobID]
	if op == nil || op.principalID != principal || op.setupAdmissionEnvelope == nil || op.setupAdmissionPin == nil || !reflect.DeepEqual(*op.setupAdmissionEnvelope, prepared) || op.setupLease == nil {
		m.mu.Unlock()
		return seam.LocalModelSetupJob{}, unavailableSetupJob()
	}
	if op.setupReconciling {
		m.mu.Unlock()
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "Gormlin is checking the setup status. Try again shortly."}
	}
	op.setupReconciling = true
	m.bumpSetupProjection()
	attempt := op.setupAdmissionPin
	resolved := attempt.admissionResolved
	m.mu.Unlock()
	m.changedOperation(op)
	defer func() {
		m.mu.Lock()
		op.setupReconciling = false
		m.bumpSetupProjection()
		m.mu.Unlock()
		m.changedOperation(op)
		m.maybeReleaseSetupLease(op)
	}()
	if err := ctx.Err(); err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	store, err := m.readSetupJobStore()
	if err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	if !resolved {
		if err = m.confirmUncertainSetupAdmission(ctx, store, op, attempt, prepared); err != nil {
			return seam.LocalModelSetupJob{}, err
		}
	}
	// Keep the exact attempt and lease on the operation until Jobs has taken
	// release ownership. A busy transfer resumes here without repeating the
	// already completed confirmation.
	transferred, _ := attempt.transferRelease()
	if !transferred {
		return seam.LocalModelSetupJob{}, &Error{Cause: "persistence_unconfirmed", Message: "Setup admission was confirmed, but its storage release is still pending. Check again."}
	}
	m.mu.Lock()
	if op.setupAdmissionEnvelope == nil || op.setupAdmissionPin != attempt || !attempt.admissionResolved || !reflect.DeepEqual(*op.setupAdmissionEnvelope, prepared) {
		m.mu.Unlock()
		return seam.LocalModelSetupJob{}, unavailableSetupJob()
	}
	op.setupAdmissionEnvelope = nil
	op.setupAdmissionPin = nil
	m.bumpSetupProjection()
	m.mu.Unlock()
	if err = m.persistSetupExpected(ctx, op, setupJobVersion(prepared), true); err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	view, err := m.ReadSetupJob(context.Background(), principal, jobID)
	if err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	return setupJobWire(view), nil
}

// confirmUncertainSetupAdmission verifies the original pinned write. The
// short final projection guard is acquired under Manager.mu.
func (m *Manager) confirmUncertainSetupAdmission(ctx context.Context, store *jobfiles.Store, op *operation, attempt *setupPinnedAttempt, prepared jobfiles.Job) error {
	if attempt.store == nil || !attempt.store.SameAuthority(store) || !reflect.DeepEqual(attempt.prepared, prepared) {
		return unavailableSetupJob()
	}
	guard, err := prepareSetupWriteGuard(ctx, store, attempt)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &Error{Cause: "persistence_unconfirmed", Message: "The original setup admission remains unconfirmed; no setup was started."}
	}
	defer guard.close()
	m.mu.Lock()
	if op.setupAdmissionEnvelope == nil || op.setupAdmissionPin != attempt || !reflect.DeepEqual(*op.setupAdmissionEnvelope, prepared) {
		m.mu.Unlock()
		return unavailableSetupJob()
	}
	cleanup, err := guard.publish(ctx, func() func() {
		attempt.admissionResolved = true
		m.bumpSetupProjection()
		return func() {
			attempt.admissionResolved = false
			m.bumpSetupProjection()
		}
	})
	m.mu.Unlock()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &Error{Cause: "persistence_unconfirmed", Message: "The original setup admission changed while it was being confirmed."}
	}
	if cleanup != nil {
		cleanup()
	}
	return nil
}
