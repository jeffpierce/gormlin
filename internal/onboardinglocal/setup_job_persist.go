package onboardinglocal

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// persistSetup serializes owner writes and does not notify while holding its
// gate. A failed replacement is uncertain and stops future new effects.
func (m *Manager) persistSetup(op *operation) error {
	return m.persistSetupExpected(context.Background(), op, "", false)
}

func (m *Manager) persistSetupExpected(ctx context.Context, op *operation, expectedVersion string, reconcile bool) error {
	return m.persistSetupFenced(ctx, op, expectedVersion, nil, reconcile)
}

func (m *Manager) persistSetupFenced(ctx context.Context, op *operation, expectedVersion string, fence *setupAggregateFence, wantReconcile bool) error {
	if op == nil || op.kind != "embedding_setup" || op.setupJobID == "" {
		return nil
	}
	m.mu.Lock()
	if op.setupLease == nil || op.setupLease.releasing || op.setupLease.handedOff || (op.setupAggregateFence != nil && op.setupAggregateFence != fence) {
		m.mu.Unlock()
		return &Error{Cause: "persistence_unconfirmed", Message: "The setup owner is no longer available to save this status."}
	}
	op.setupStatusPreparations++
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		op.setupStatusPreparations--
		m.mu.Unlock()
		m.maybeReleaseSetupLease(op)
	}()
	m.setupMu.Lock()
	setupLocked := true
	unlockSetup := func() {
		if setupLocked {
			setupLocked = false
			m.setupMu.Unlock()
		}
	}
	defer unlockSetup()
	if err := ctx.Err(); err != nil {
		unlockSetup()
		return err
	}
	store := m.setupJobs
	m.mu.Lock()
	if op.setupStatusAttempt != nil {
		m.mu.Unlock()
		unlockSetup()
		return &Error{Cause: "persistence_unconfirmed", Message: "The previous setup status write remains unconfirmed."}
	}
	m.mu.Unlock()
	write, err := m.beginSetupAuxPin(ctx, store, op.setupJobID, op)
	if err != nil {
		unlockSetup()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return m.failSetupStatusWrite(op, err)
	}
	keepWrite := false
	defer func() {
		if !keepWrite {
			m.finishSetupAuxPin(write)
		}
	}()
	job, archived, err := store.ReadRetained(op.setupJobID)
	if err == nil && archived {
		err = errors.New("setup job is archived")
	}
	var body setupJobBody
	if err == nil {
		body, err = decodeSetupJob(job)
		if err == nil && (body.PrincipalID != op.principalID || body.CommandID != op.id || body.Consent.toSeam() != op.consent) {
			err = errors.New("setup job identity changed")
		}
	}
	if err == nil && expectedVersion != "" && setupJobVersion(job) != expectedVersion {
		unlockSetup()
		m.finishSetupAuxPin(write)
		return &Error{Cause: "target_mismatch", Message: "The setup job changed. Refresh before retrying."}
	}
	var originalView seam.LocalModelOperation
	var originalCancel bool
	var resourceRevision uint64
	var cancelPending bool
	var aggregateDirty bool
	var aggregateRevision uint64
	if err == nil {
		m.mu.Lock()
		originalView, originalCancel = op.view, op.cancelRequested
		cancelPending = op.setupCancelPending == 2
		aggregateDirty, aggregateRevision = op.setupAggregateDirty, op.setupAggregateRevision
		body.Operation, body.CancelRequested = originalView, originalCancel
		if wantReconcile {
			if body.Operation.Status == seam.LocalModelQueued || body.Operation.Status == seam.LocalModelRunning {
				body.Operation.Status = seam.LocalModelInterrupted
			}
			body.Operation.Cause = "outcome_unknown"
			if m.setupCleanupUnconfirmedLocked(op) {
				body.Operation.Cause = "process_cleanup_unconfirmed"
			} else if op.cancelRequested {
				body.Operation.Cause = "cancel_requested"
			}
			body.Operation.ObservedAt = now()
		}
		if cancelPending {
			body.Operation.Status = seam.LocalModelCancelled
			body.Operation.Cause = "cancel_requested"
			body.Operation.ObservedAt = now()
		}
		body.EffectPhase, body.EffectState = op.effectPhase, op.effectState
		body.Resources = append([]setupResource(nil), op.setupResources...)
		resourceRevision = op.setupResourceRevision
		body.CleanupUnconfirmed, body.CleanupAtRisk = m.setupStatusCleanupLocked(op)
		if fence != nil {
			if !fence.validLocked(m, op) {
				m.mu.Unlock()
				unlockSetup()
				m.finishSetupAuxPin(write)
				return &Error{Cause: "target_mismatch", Message: "The setup cleanup changed. Refresh before retrying."}
			}
			body.Operation = fence.candidate
			body.CleanupUnconfirmed, body.CleanupAtRisk = false, false
		}
		m.mu.Unlock()
		var raw []byte
		raw, err = json.Marshal(body)
		if err == nil {
			next := job
			next.Body = raw
			next.State, next.Cause = setupEnvelopeState(body.Operation.Status), body.Operation.Cause
			if body.CleanupUnconfirmed {
				next.State = jobfiles.StateRunning
			}
			err = write.setPrepared(jobfiles.PrepareActiveReplacement(next))
		}
	}
	if err != nil {
		unlockSetup()
		m.finishSetupAuxPin(write)
		return m.failSetupStatusWrite(op, err)
	}
	attempt := &setupStatusAttempt{write: write, expected: job, original: originalView, candidate: body.Operation, cancelRequested: originalCancel, resourceRevision: resourceRevision, effectPhase: body.EffectPhase, effectState: body.EffectState, cleanup: body.CleanupUnconfirmed, atRisk: body.CleanupAtRisk, reconcile: wantReconcile, inFlight: true, fence: fence, cancelPending: cancelPending, aggregateDirty: aggregateDirty, aggregateRevision: aggregateRevision}
	m.mu.Lock()
	if fence != nil && !fence.validLocked(m, op) {
		m.mu.Unlock()
		unlockSetup()
		m.finishSetupAuxPin(write)
		return &Error{Cause: "target_mismatch", Message: "The setup cleanup changed. Refresh before retrying."}
	}
	op.setupStatusAttempt = attempt
	op.setupPersistError = true
	keepWrite = true
	m.bumpSetupProjection()
	m.mu.Unlock()
	unlockSetup()
	// A panic in the notification before writer admission is a definite
	// no-attempt. Once admission starts, retain the exact candidate and pin.
	defer func() {
		if p := recover(); p != nil {
			_ = write.notifyOnce()
			m.mu.Lock()
			if op.setupStatusAttempt == attempt {
				attempt.inFlight = false
				m.bumpSetupProjection()
			}
			m.mu.Unlock()
			panic(p)
		}
	}()
	m.changedOperation(op)
	m.mu.Lock()
	attempt.attempted = true
	m.mu.Unlock()
	matched, attempted, writeErr := write.write(ctx, job)
	m.mu.Lock()
	attempt.attempted = attempted
	if !attempted {
		m.bumpSetupProjection()
		m.mu.Unlock()
		_ = write.notifyOnce()
		if m.abandonUnattemptedSetupFence(op, attempt) {
			if writeErr != nil {
				return writeErr
			}
			return &Error{Cause: "setup_busy", Message: "The setup status was not written. Refresh before retrying."}
		}
		m.mu.Lock()
		if op.setupStatusAttempt == attempt {
			attempt.inFlight = false
			m.bumpSetupProjection()
		}
		m.mu.Unlock()
		m.changedOperation(op)
		if writeErr != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if writeErr == nil && !matched {
			writeErr = errors.New("setup job changed before persistence")
		}
		return m.failSetupStatusWrite(op, writeErr)
	}
	m.mu.Unlock()
	if noticeErr := write.notifyOnce(); noticeErr != nil {
		m.mu.Lock()
		attempt.inFlight = false
		m.bumpSetupProjection()
		m.mu.Unlock()
		return m.failSetupStatusWrite(op, noticeErr)
	}
	if writeErr != nil {
		m.mu.Lock()
		attempt.inFlight = false
		m.bumpSetupProjection()
		m.mu.Unlock()
		return m.failSetupStatusWrite(op, writeErr)
	}
	if err = m.confirmSetupStatusAttempt(context.Background(), op, attempt); err != nil {
		m.mu.Lock()
		attempt.inFlight = false
		m.bumpSetupProjection()
		m.mu.Unlock()
		return m.failSetupStatusWrite(op, err)
	}
	return nil
}
func (m *Manager) failSetupStatusWrite(op *operation, cause error) error {
	if cause == nil {
		cause = errors.New("setup status write could not be confirmed")
	}
	m.mu.Lock()
	op.setupPersistError = true
	if op.cancel != nil {
		op.cancel()
	}
	m.bumpSetupProjection()
	m.mu.Unlock()
	m.changedOperation(op)
	m.log.Warn("embedding setup persistence could not be confirmed", "module", "onboarding.local", "operation_id", op.id, "cause_type", "persistence_unconfirmed")
	return &Error{Cause: "persistence_unconfirmed", Message: "The setup state could not be saved; its outcome is unconfirmed."}
}
func setupEnvelopeState(status seam.LocalModelOperationStatus) string {
	switch status {
	case seam.LocalModelSucceeded:
		return jobfiles.StateDone
	case seam.LocalModelFailed:
		return jobfiles.StateFailed
	case seam.LocalModelCancelled:
		return jobfiles.StateCancelled
	case seam.LocalModelInterrupted:
		return jobfiles.StateInterrupted
	default:
		return jobfiles.StateRunning
	}
}
func (m *Manager) setupEffectIntent(op *operation, phase string) bool {
	m.mu.Lock()
	if op.cancelRequested || op.ctx.Err() != nil || op.setupPersistError || op.setupAggregateFence != nil {
		m.mu.Unlock()
		return false
	}
	op.effectPhase, op.effectState = phase, "intent"
	m.bumpSetupProjection()
	m.mu.Unlock()
	if m.persistSetup(op) != nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if op.cancelRequested || m.closed || op.setupPersistError || op.ctx.Err() != nil {
		return false
	}
	// Cancellation takes this same lock. An effect admitted here precedes a
	// later cancellation; the durable intent keeps its outcome uncertain.
	op.effectAdmitted = true
	return true
}
func (m *Manager) setupEffectFinished(op *operation, err error) bool {
	m.mu.Lock()
	op.effectAdmitted = false
	if err == nil {
		op.effectState = "completed"
	} else {
		op.effectState = "unconfirmed"
	}
	m.bumpSetupProjection()
	m.mu.Unlock()
	return m.persistSetup(op) == nil
}
