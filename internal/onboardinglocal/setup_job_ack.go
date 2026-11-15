package onboardinglocal

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (m *Manager) acknowledgeSetupJobOwned(ctx context.Context, principal seam.OpaqueID, jobID, expectedVersion string) (seam.LocalModelSetupJob, error) {
	if ctx == nil || principal == "" || jobID == "" || len(expectedVersion) != 64 {
		return seam.LocalModelSetupJob{}, unavailableSetupJob()
	}
	store, err := m.readSetupJobStore()
	if err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	ownerSlot, err := m.beginSetupAuxOwner(ctx, store, jobID)
	if err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	release := func() { m.finishSetupAux(ownerSlot) }
	owned := false
	defer func() {
		if !owned {
			release()
		}
	}()
	// The pin predates the read whose exact bytes qualify this action.
	attempt, err := m.beginSetupAuxPin(ctx, store, jobID, nil)
	if err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	defer func() {
		if !owned {
			m.finishSetupAuxPin(attempt)
		}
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
	job, archived, err := store.ReadRetained(jobID)
	if err != nil {
		unlockSetup()
		if jobfiles.IsMissing(err) {
			return seam.LocalModelSetupJob{}, unavailableSetupJob()
		}
		return seam.LocalModelSetupJob{}, unavailableSetupStorage()
	}
	var body setupJobBody
	body, err = decodeSetupJob(job)
	if err != nil {
		unlockSetup()
		return seam.LocalModelSetupJob{}, unavailableSetupStorage()
	}
	if body.PrincipalID != principal {
		unlockSetup()
		return seam.LocalModelSetupJob{}, unavailableSetupJob()
	}
	if setupJobVersion(job) != expectedVersion {
		unlockSetup()
		return seam.LocalModelSetupJob{}, &Error{Cause: "target_mismatch", Message: "The setup job changed. Refresh before reviewing it."}
	}
	if archived {
		unlockSetup()
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_unarchive_required", Message: "Unarchive this setup job before reviewing its outcome."}
	}
	m.mu.Lock()
	op := m.ops[job.ID]
	live := (op != nil && op.principalID == principal && op.setupJobID == jobID && op.setupLease != nil) || m.setupRecoveries[jobID] || m.setupColdAttempts[jobID] != nil
	m.mu.Unlock()
	if live {
		unlockSetup()
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "Wait for the setup owner to settle before reviewing its outcome."}
	}
	view := m.projectSetupJob(job, false, body)
	if view.EffectPhase == "" || !setupOutcomeNeedsReview(view) {
		unlockSetup()
		return seam.LocalModelSetupJob{}, &Error{Cause: "invalid_request", Message: "This setup has no interrupted or uncertain outcome to acknowledge."}
	}
	if body.EffectAcknowledged {
		unlockSetup()
		return setupJobWire(view), nil
	}
	scope, err := m.ensureStateDelivery().TryReserve(body.CommandID)
	if err != nil {
		unlockSetup()
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "Setup state delivery is busy; retry before reviewing the outcome."}
	}
	scopeOwned := true
	defer func() {
		if scopeOwned {
			m.finishColdScope(scope)
		}
	}()
	body.EffectAcknowledged = true
	raw, err := json.Marshal(body)
	if err == nil {
		next := job
		next.Body = raw
		err = attempt.setPrepared(jobfiles.PrepareActiveReplacement(next))
	}
	if err != nil {
		unlockSetup()
		return seam.LocalModelSetupJob{}, err
	}
	cold := &setupColdAttempt{principal: principal, original: job, attempt: attempt, phase: "ack", release: release, stateScope: scope}
	if err = m.registerSetupColdAttempt(cold); err != nil {
		unlockSetup()
		return seam.LocalModelSetupJob{}, err
	}
	owned = true
	defer m.retainSetupColdOnPanic(cold, &scopeOwned)
	defer unlockSetup()
	// Until the writer returns a definite no-attempt result, a panic must
	// preserve this exact attempt and must not authorize a second write.
	m.mu.Lock()
	cold.attempted = true
	m.mu.Unlock()
	matched, attempted, writeErr := attempt.write(ctx, job)
	unlockSetup()
	m.notifySetupColdAttempt(cold)
	notifyErr := attempt.notifyOnce()
	m.mu.Lock()
	cold.attempted = attempted
	m.mu.Unlock()
	if !attempted {
		m.abandonSetupColdAttempt(cold)
		if writeErr != nil {
			return seam.LocalModelSetupJob{}, writeErr
		}
		return seam.LocalModelSetupJob{}, &Error{Cause: "target_mismatch", Message: "The setup job changed. Refresh before reviewing it."}
	}
	if writeErr != nil || notifyErr != nil || !matched {
		scopeOwned = false
		m.leaveSetupColdAttempt(cold)
		if writeErr == nil {
			writeErr = notifyErr
		}
		return seam.LocalModelSetupJob{}, setupColdAttemptError(writeErr)
	}
	if err = m.finalizeSetupColdAttempt(ctx, cold); err != nil {
		scopeOwned = false
		m.leaveSetupColdAttempt(cold)
		return seam.LocalModelSetupJob{}, setupColdAttemptError(err)
	}
	release()
	view, err = m.ReadSetupJob(context.Background(), principal, jobID)
	if err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	return setupJobWire(view), nil
}
