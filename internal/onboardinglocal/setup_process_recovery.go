package onboardinglocal

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func recoverableSetupProcess(resource setupResource) bool {
	id := resource.Identity.Process
	return resource.Kind == "process" && (resource.State == "observed" || resource.State == "unconfirmed") && resource.Identity.Provenance == "native_process_group" && id != nil &&
		id.MachineID != "" && len(id.MachineID) <= 512 && id.PID != 0 && id.CreationToken != "" && len(id.CreationToken) <= 512
}

func callSetupProcessRecovery(ctx context.Context, recoverFn func(context.Context, seam.HostProcessIdentity) (seam.OrphanOutcome, error), identity seam.HostProcessIdentity) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("setup process recovery outcome is unconfirmed")
		}
	}()
	_, err = recoverFn(ctx, identity)
	return err
}

// RecoverSetupProcess makes at most one explicit cold recovery attempt for a
// recorded native group. A retained intent is never replayed as a new signal.
func (m *Manager) recoverSetupProcessOwned(ctx context.Context, principal seam.OpaqueID, jobID, resourceID, expectedVersion, commandID string) (seam.LocalModelSetupJob, error) {
	if ctx == nil || principal == "" || jobID == "" || invalidToken(resourceID, 64) || len(expectedVersion) != 64 || invalidToken(commandID, 128) {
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
	transferred := false
	defer func() {
		if !transferred {
			release()
		}
	}()
	attempt, err := m.beginSetupAuxPin(ctx, store, jobID, nil)
	if err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	defer func() {
		if !transferred {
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
	m.mu.Lock()
	pending := m.setupColdAttempts[jobID]
	m.mu.Unlock()
	if pending != nil {
		unlockSetup()
		if pending.principal != principal {
			return seam.LocalModelSetupJob{}, unavailableSetupJob()
		}
		if pending.phase == "ack" {
			return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "The setup review is still being saved."}
		}
		if pending.commandID != commandID || pending.resourceID != resourceID || pending.requestVersion != expectedVersion {
			return seam.LocalModelSetupJob{}, &Error{Cause: "target_mismatch", Message: "The recovery command has different approval details."}
		}
		view, readErr := m.ReadSetupJob(ctx, principal, jobID)
		if readErr != nil {
			return seam.LocalModelSetupJob{}, readErr
		}
		return setupJobWire(view), &Error{Cause: "persistence_unconfirmed", Message: "The prior setup status is still unconfirmed; refresh and retry saving it."}
	}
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
	index := -1
	for i := range body.Resources {
		resource := &body.Resources[i]
		if resource.RecoveryCommand == commandID {
			if resource.ID != resourceID {
				unlockSetup()
				return seam.LocalModelSetupJob{}, &Error{Cause: "target_mismatch", Message: "The recovery command belongs to another resource."}
			}
			if resource.RecoveryVersion == "" {
				unlockSetup()
				return seam.LocalModelSetupJob{}, &Error{Cause: "recovery_replay_unconfirmed", Message: "The original recovery version is unavailable; no new recovery was started."}
			}
			if resource.RecoveryVersion != expectedVersion {
				unlockSetup()
				return seam.LocalModelSetupJob{}, &Error{Cause: "target_mismatch", Message: "The recovery command has different approval details."}
			}
			view := m.projectSetupJob(job, archived, body)
			unlockSetup()
			return setupJobWire(view), nil
		}
		if resource.ID == resourceID {
			index = i
		}
	}
	if archived || setupJobVersion(job) != expectedVersion {
		unlockSetup()
		return seam.LocalModelSetupJob{}, &Error{Cause: "target_mismatch", Message: "Unarchive and refresh the exact setup job before recovery."}
	}
	if index < 0 || (runtime.GOOS != "linux" && runtime.GOOS != "darwin") {
		unlockSetup()
		return seam.LocalModelSetupJob{}, &Error{Cause: "recovery_unavailable", Message: "This setup resource cannot be recovered on this host."}
	}
	resource := &body.Resources[index]
	if !recoverableSetupProcess(*resource) || resource.RecoveryState != "" || resource.State == "released" || resource.State == "not_created" {
		unlockSetup()
		return seam.LocalModelSetupJob{}, &Error{Cause: "recovery_unavailable", Message: "This process recovery is unavailable or has already been attempted."}
	}
	scope, err := m.ensureStateDelivery().TryReserve(body.CommandID)
	if err != nil {
		unlockSetup()
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "Setup state delivery is busy; retry before starting recovery."}
	}
	scopeOwned := true
	defer func() {
		if scopeOwned {
			m.finishColdScope(scope)
		}
	}()
	m.mu.Lock()
	op := m.ops[jobID]
	if m.closed || (op != nil && op.setupLease != nil) || m.setupRecoveries[jobID] || m.setupColdAttempts[jobID] != nil {
		m.mu.Unlock()
		unlockSetup()
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "The setup owner is active or stopping."}
	}
	if m.setupRecoveries == nil {
		m.setupRecoveries = make(map[string]bool)
	}
	m.setupRecoveries[jobID] = true
	m.bumpSetupProjection()
	m.wg.Add(1)
	m.mu.Unlock()
	releaseOwner := func() {
		release()
		m.mu.Lock()
		delete(m.setupRecoveries, jobID)
		m.bumpSetupProjection()
		m.mu.Unlock()
	}
	defer m.wg.Done()
	defer func() {
		if !transferred {
			m.mu.Lock()
			delete(m.setupRecoveries, jobID)
			m.bumpSetupProjection()
			m.mu.Unlock()
		}
	}()
	identity := *resource.Identity.Process
	resource.RecoveryCommand, resource.RecoveryVersion, resource.RecoveryState = commandID, expectedVersion, "intent"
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
	cold := &setupColdAttempt{principal: principal, original: job, attempt: attempt, phase: "intent", release: releaseOwner, commandID: commandID, resourceID: resourceID, requestVersion: expectedVersion, stateScope: scope}
	if err = m.registerSetupColdAttempt(cold); err != nil {
		unlockSetup()
		return seam.LocalModelSetupJob{}, err
	}
	transferred = true
	defer m.retainSetupColdOnPanic(cold, &scopeOwned)
	defer unlockSetup()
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
		return seam.LocalModelSetupJob{}, &Error{Cause: "target_mismatch", Message: "The setup job changed before recovery."}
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
	outcome, err := m.prepareSetupProcessRecoveryOutcome(ctx, store, jobID, principal, resourceID, commandID)
	if err != nil {
		releaseOwner()
		return seam.LocalModelSetupJob{}, &Error{Cause: "recovery_unconfirmed", Message: "Recovery could not be prepared; no process signal was sent."}
	}
	outcomeCold := &setupColdAttempt{principal: principal, original: outcome.original, attempt: outcome.attempt, phase: "outcome", release: releaseOwner, commandID: commandID, resourceID: resourceID, requestVersion: expectedVersion, stateScope: scope}
	if err = m.registerSetupColdAttempt(outcomeCold); err != nil {
		m.finishSetupAuxPin(outcome.attempt)
		releaseOwner()
		return seam.LocalModelSetupJob{}, &Error{Cause: "recovery_unconfirmed", Message: "Recovery could not be prepared; no process signal was sent."}
	}
	defer m.retainSetupColdOnPanic(outcomeCold, &scopeOwned)
	m.notifySetupColdAttempt(outcomeCold)
	recoverFn := m.setupRecoverProcess
	if recoverFn == nil {
		recoverFn = jobprocess.KillOrphan
	}
	m.mu.Lock()
	recoveryErr := ctx.Err()
	if recoveryErr == nil && m.closed {
		recoveryErr = errors.New("host is stopping")
	}
	m.mu.Unlock()
	if recoveryErr == nil {
		recoveryErr = callSetupProcessRecovery(ctx, recoverFn, identity)
	}
	retained, err := m.finishSetupProcessRecovery(outcome, outcomeCold, recoveryErr == nil)
	if retained {
		m.mu.Lock()
		stillOwned := m.setupColdAttempts[jobID] == outcomeCold
		if stillOwned {
			scopeOwned = false
		}
		m.mu.Unlock()
		if stillOwned {
			m.leaveSetupColdAttempt(outcomeCold)
		}
		return seam.LocalModelSetupJob{}, err
	}
	releaseOwner()
	m.notifySetupColdAttempt(outcomeCold)
	if err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	view, err := m.ReadSetupJob(context.Background(), principal, jobID)
	if err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	if recoveryErr != nil {
		return setupJobWire(view), &Error{Cause: "recovery_unconfirmed", Message: "The process group outcome could not be confirmed. Refresh before taking further action."}
	}
	return setupJobWire(view), nil
}
