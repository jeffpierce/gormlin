package onboardinglocal

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// readOwnedSetupPending projects a principal-qualified owner observation while
// Jobs reports an unknown write. It does not attribute that write to this owner
// or claim the attempted bytes were saved.
func (m *Manager) readOwnedSetupPending(store *jobfiles.Store, principal seam.OpaqueID, jobID string) (jobfiles.Job, error) {
	m.mu.Lock()
	var original, prepared jobfiles.Job
	var write *setupPinnedAttempt
	if cold := m.setupColdAttempts[jobID]; cold != nil && cold.principal == principal && cold.attempted {
		original, write = cold.original, cold.attempt
	} else if op := m.ops[jobID]; op != nil && op.kind == "embedding_setup" && op.principalID == principal && op.setupJobID == jobID && op.setupLease != nil && op.setupPersistError {
		if op.setupAdmissionEnvelope != nil && op.setupAdmissionPin != nil {
			original, write = *op.setupAdmissionEnvelope, op.setupAdmissionPin
		} else if status := op.setupStatusAttempt; status != nil && status.attempted {
			original, write = status.expected, status.write
		}
	}
	if write != nil {
		prepared = write.prepared
	}
	original.Body = append([]byte(nil), original.Body...)
	prepared.Body = append([]byte(nil), prepared.Body...)
	m.mu.Unlock()
	if write == nil || write.pin == nil || write.store == nil || !write.store.SameAuthority(store) || original.ID != jobID || prepared.ID != jobID || original.Kind != SetupJobKind || prepared.Kind != SetupJobKind {
		return jobfiles.Job{}, unavailableSetupStorage()
	}
	body, err := decodeSetupJob(original)
	if err != nil || body.PrincipalID != principal {
		return jobfiles.Job{}, unavailableSetupJob()
	}
	candidate, err := decodeSetupJob(prepared)
	if err != nil || candidate.PrincipalID != principal || candidate.CommandID != body.CommandID || candidate.Consent != body.Consent {
		return jobfiles.Job{}, unavailableSetupStorage()
	}
	return original, nil
}

// retrySetupPersistenceOwned retries only a stopped owner's frozen status. It
// never launches an effect or asserts that cleanup is complete.
func (m *Manager) retrySetupPersistenceOwned(ctx context.Context, principal seam.OpaqueID, jobID, expectedVersion string) (seam.LocalModelSetupJob, error) {
	if ctx == nil || principal == "" || jobID == "" || len(expectedVersion) != 64 {
		return seam.LocalModelSetupJob{}, unavailableSetupJob()
	}
	if handled, row, err := m.retrySetupColdAttempt(ctx, principal, jobID, expectedVersion); handled {
		return row, err
	}
	if prepared, pending := m.pendingSetupAdmission(principal, jobID); pending {
		return m.retryUncertainSetupAdmission(ctx, principal, jobID, expectedVersion, prepared)
	}
	view, err := m.ReadSetupJob(ctx, principal, jobID)
	if err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	if view.Archived {
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_unarchive_required", Message: "Unarchive this setup job before retrying its saved status."}
	}
	if view.Version != expectedVersion {
		return seam.LocalModelSetupJob{}, &Error{Cause: "target_mismatch", Message: "The setup job changed. Refresh before retrying."}
	}
	m.mu.Lock()
	op := m.ops[jobID]
	if op == nil || op.principalID != principal || op.setupJobID != jobID {
		m.mu.Unlock()
		return seam.LocalModelSetupJob{}, &Error{Cause: "operation_not_found", Message: "The prior setup owner is no longer available; review its retained outcome."}
	}
	select {
	case <-op.done:
	default:
		m.mu.Unlock()
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "Wait for the setup worker to settle before retrying its saved status."}
	}
	if op.effectAdmitted {
		m.mu.Unlock()
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "A setup effect is still in progress."}
	}
	for path, owner := range m.retainedPaths {
		if owner != op {
			continue
		}
		lock := m.retainedPathLocks[path]
		if m.pathAttempts[path] != nil || (lock != nil && (lock.active || (lock.cleanup != nil && !lock.cleanup.ready))) {
			m.mu.Unlock()
			return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "Wait for the current setup cleanup attempt to settle."}
		}
	}
	needed := op.setupPersistError || op.setupAggregateDirty
	statusAttempt := op.setupStatusAttempt
	if needed && op.setupReconciling {
		m.mu.Unlock()
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "The setup status is already being reconciled."}
	}
	if needed {
		op.setupReconciling = true
		m.bumpSetupProjection()
	}
	m.mu.Unlock()
	if needed {
		m.changedOperation(op)
		defer func() {
			m.mu.Lock()
			op.setupReconciling = false
			m.bumpSetupProjection()
			m.mu.Unlock()
			m.changedOperation(op)
			m.maybeReleaseSetupLease(op)
		}()
		if statusAttempt != nil {
			if err := m.retrySetupStatusAttempt(ctx, op, statusAttempt); err != nil {
				return seam.LocalModelSetupJob{}, &Error{Cause: "persistence_unconfirmed", Message: "The original setup status write remains unconfirmed."}
			}

			m.mu.Lock()
			stillPending := op.setupPersistError || op.setupAggregateDirty
			m.mu.Unlock()
			if stillPending {
				return seam.LocalModelSetupJob{}, &Error{Cause: "persistence_unconfirmed", Message: "Setup changed during confirmation; refresh before retrying its saved status."}
			}
		} else if err := m.persistSetupExpected(ctx, op, expectedVersion, true); err != nil {
			return seam.LocalModelSetupJob{}, err
		}
		m.mu.Lock()
		stillPending := op.setupPersistError || op.setupAggregateDirty
		m.mu.Unlock()
		if stillPending {
			return seam.LocalModelSetupJob{}, &Error{Cause: "persistence_unconfirmed", Message: "Setup changed during confirmation; refresh before retrying its saved status."}
		}
		m.mu.Lock()
		forgot := m.forgetPersistedReleasedPathsLocked(op)
		if forgot {
			m.clearReconciledCleanupCauseLocked(op)
		}
		m.mu.Unlock()
		if forgot {
			m.changedOperation(op)
		}
		if forgot {
			// The first saved snapshot still included the retained path. Record
			// its already-observed release before releasing the owner lease.
			if err := m.persistSetup(op); err != nil {
				return seam.LocalModelSetupJob{}, err
			}
		}
		// A confirmed replacement remains observable even if the caller
		// cancels after the write was admitted.
		ctx = context.Background()
	}
	view, err = m.ReadSetupJob(ctx, principal, jobID)
	if err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	return setupJobWire(view), nil
}
