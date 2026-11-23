package onboardinglocal

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (m *Manager) startEmbeddingSetupForPrincipalOwned(ctx context.Context, principal seam.OpaqueID, commandID string, consent seam.LocalModelSetupConsent) (result seam.LocalModelSnapshot, resultErr error) {
	if ctx == nil || invalidToken(string(principal), 128) || invalidToken(commandID, 128) ||
		(consent.Action != "install" && consent.Action != "start" && consent.Action != "pull") ||
		consent.ConfigRevision == 0 || consent.Endpoint == "" || invalidToken(consent.Model, 256) {
		return seam.LocalModelSnapshot{}, &Error{Cause: "invalid_request", Message: "Setup requires an operator, command and observed target."}
	}
	if err := ctx.Err(); err != nil {
		return seam.LocalModelSnapshot{}, err
	}
	if m.trySetupPinRelease() {
		return seam.LocalModelSnapshot{}, &Error{Cause: "setup_busy", Message: "Setup storage is still releasing a previous admission; check again."}
	}
	m.mu.Lock()
	store := m.setupJobs
	if store == nil || !m.setupLifecycleReady {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, unavailableSetupStorage()
	}
	if m.closed || m.setupAdmission || m.setupPinRelease != nil {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, &Error{Cause: "setup_busy", Message: "Setup admission is busy or the host is stopping; check again."}
	}
	slot := &setupPinRelease{}
	m.setupAdmission = true
	m.setupPinRelease = slot
	m.setupAdmissionJob = setupJobID(principal, commandID)
	m.bumpSetupProjection()
	m.wg.Add(1)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if slot.ticket != nil && slot.ticket.reservation == nil {
			m.retireSetupReleaseTicketLocked(slot.ticket)
		}
		if slot.ownerTicket != nil && slot.ownerTicket.reservation == nil {
			m.retireSetupReleaseTicketLocked(slot.ownerTicket)
		}
		if m.setupPinRelease == slot && !slot.ready {
			m.setupPinRelease = nil
		}
		m.setupAdmission = false
		m.setupAdmissionJob = ""
		m.bumpSetupProjection()
		m.mu.Unlock()
		defer m.wg.Done()
		m.changedGlobal()
	}()
	jobID := setupJobID(principal, commandID)
	if replay, err, handled := m.replayPendingSetupAdmission(ctx, principal, jobID, commandID, consent); handled {
		return replay, err
	}
	m.mu.Lock()
	slot.ticket = m.reserveSetupReleaseTicketLocked(slot)
	if slot.ticket == nil {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, &Error{Cause: "setup_busy", Message: "Setup completion tracking is full; check existing operations and retry."}
	}
	m.mu.Unlock()
	reservation, err := waitJobsBusy(ctx, m, "reserve_pin_handoff", store.TryReserveFinalizationHandoff)
	if err != nil {
		return seam.LocalModelSnapshot{}, m.setupStorageRefused("reserve_pin_handoff", err)
	}
	m.mu.Lock()
	slot.reservation = reservation
	slot.ticket.reservation = reservation
	m.signalSetupReleaseWatcherLocked()
	closed := m.closed
	m.mu.Unlock()
	var write *setupPinnedAttempt
	transferred := false
	noAttempt := false
	defer func() {
		if !transferred {
			pending := m.handoffSetupPinRelease(slot, write)
			if pending && noAttempt && ctx.Err() == nil {
				result = seam.LocalModelSnapshot{}
				resultErr = &Error{Cause: "setup_release_pending", Message: "This attempt did not start, but another submission may have been accepted. Check the original operation after setup storage is released."}
			}
		}
	}()
	if closed {
		return seam.LocalModelSnapshot{}, m.setupStorageRefused("closed", nil)
	}
	write, err = waitJobsBusy(ctx, m, "pin_attempt", func() (*setupPinnedAttempt, error) {
		return beginSetupAdmissionPinnedAttempt(ctx, store, jobID, reservation)
	})
	if err != nil {
		return seam.LocalModelSnapshot{}, m.setupStorageRefused("pin_attempt", err)
	}
	job, _, err := store.ReadRetained(jobID)
	if err == nil {
		body, decodeErr := decodeSetupJob(job)
		if decodeErr != nil || body.PrincipalID != principal || body.CommandID != commandID || body.Consent.toSeam() != consent {
			return seam.LocalModelSnapshot{}, &Error{Cause: "target_mismatch", Message: "The setup command has different approval details."}
		}
		return m.readSetupForPrincipalOwned(ctx, principal, commandID)
	}
	if !jobfiles.IsMissing(err) {
		return seam.LocalModelSnapshot{}, m.setupStorageRefused("read_existing", err)
	}
	stateScope, err := m.ensureStateDelivery().TryReserve(commandID)
	if err != nil {
		return seam.LocalModelSnapshot{}, stateDeliveryAdmissionError()
	}
	retainScope := false
	defer func() {
		if !retainScope {
			stateScope.Release()
		}
	}()
	revision, endpoint, model, err := m.embeddingConfig(ctx)
	if err != nil {
		return seam.LocalModelSnapshot{}, err
	}
	if !setupConsentMatches(consent, revision, endpoint, model) {
		return seam.LocalModelSnapshot{}, &Error{Cause: "configuration_changed", Message: "Ollama setup changed. Check again and review the current action."}
	}
	_, scope, _ := setupEndpoint(endpoint)
	live, ok := m.setupProjectionVersion()
	if !ok {
		return seam.LocalModelSnapshot{}, m.setupStorageRefused("projection", nil)
	}
	// An earlier setup that ended unconfirmed, or left cleanup undone, does not
	// stop a new one: a pull is a local download, and a second one at worst
	// repeats work. Only a setup that is running right now stops it.
	m.mu.Lock()
	if m.closed || m.ops[jobID] != nil {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, &Error{Cause: "setup_busy", Message: "Another setup is active or the host is stopping."}
	}
	if running := m.conflictingSetupLocked(endpoint, scope == "local"); running != nil {
		runningID, runningModel, runningAction, runningStatus := running.id, running.model, running.consent.Action, running.view.Status
		m.mu.Unlock()
		m.log.Info("onboarding setup start refused: another setup holds this endpoint", "module", "onboarding.local",
			"operation_id", commandID, "running_operation_id", runningID, "model", runningModel, "action", runningAction, "status", string(runningStatus), "cause_type", "setup_busy")
		if runningStatus != seam.LocalModelQueued && runningStatus != seam.LocalModelRunning {
			return seam.LocalModelSnapshot{}, &Error{Cause: "setup_busy", Message: "Setup " + runningID + " is still cleaning up its process or files. Try again in a moment."}
		}
		if runningAction == "pull" && consent.Action == "pull" && runningModel == model {
			return seam.LocalModelSnapshot{}, &Error{Cause: "setup_busy", Message: "Already pulling " + runningModel + " (setup " + runningID + "). Wait for it, or cancel it first."}
		}
		return seam.LocalModelSnapshot{}, &Error{Cause: "setup_busy", Message: "Setup " + runningID + " (" + runningAction + ") is already running on this endpoint. Wait for it, or cancel it first."}
	}
	m.mu.Unlock()
	m.mu.Lock()
	slot.ownerTicket = m.reserveSetupReleaseTicketLocked(slot)
	if slot.ownerTicket == nil {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, &Error{Cause: "setup_busy", Message: "Setup completion tracking is full; check existing operations and retry."}
	}
	m.mu.Unlock()
	ownerReservation, err := waitJobsBusy(ctx, m, "reserve_owner_handoff", store.TryReserveFinalizationHandoff)
	if err != nil {
		return seam.LocalModelSnapshot{}, m.setupStorageRefused("reserve_owner_handoff", err)
	}
	owner := &setupOwnerLease{reservation: ownerReservation, ticket: slot.ownerTicket}
	m.mu.Lock()
	slot.owner = owner
	slot.ownerTicket.owner = owner
	slot.ownerTicket.reservation = ownerReservation
	m.signalSetupReleaseWatcherLocked()
	closed = m.closed
	m.mu.Unlock()
	if closed {
		return seam.LocalModelSnapshot{}, m.setupStorageRefused("closed", nil)
	}
	_, err = waitJobsBusy(ctx, m, "owner_lease", func() (struct{}, error) { return struct{}{}, acquireSetupOwnerLease(ctx, store, jobID, owner) })
	if err != nil {
		return seam.LocalModelSnapshot{}, m.setupStorageRefused("owner_lease", err)
	}
	opCtx, cancel := context.WithCancel(m.ctx)
	op := &operation{stateScope: stateScope, stateAdmissionActive: true, setupAdmissionRelease: slot.reservation, id: commandID, principalID: principal, setupJobID: jobID, setupLease: owner, model: model, pullModel: model,
		endpoint: endpoint, revision: revision, kind: "embedding_setup", stage: "detect", consent: consent,
		ctx: opCtx, cancel: cancel, done: make(chan struct{}), view: seam.LocalModelOperation{OperationID: commandID,
			Kind: seam.LocalModelEmbeddingSetup, Stage: "detect", Model: model, Status: seam.LocalModelQueued,
			Endpoint: endpoint, ConfigRevision: revision, ObservedAt: now()}}
	m.mu.Lock()
	owner.ticket.op, slot.ticket.op = op, op
	m.signalSetupReleaseWatcherLocked()
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		op.stateAdmissionActive = false
		m.mu.Unlock()
		m.maybeReleaseSetupLease(op)
	}()
	body := setupJobBody{Version: 1, PrincipalID: principal, CommandID: commandID, Consent: setupConsentFrom(consent), Operation: op.view}
	raw, err := json.Marshal(body)
	if err != nil {
		cancel()
		return seam.LocalModelSnapshot{}, m.setupStorageRefused("encode", err)
	}
	prepared := jobfiles.PrepareAbsentJob(jobfiles.Job{ID: jobID, Kind: SetupJobKind, Title: "Ollama embedding setup", State: jobfiles.StateRunning, CreatedAt: time.Now().UTC(), Body: raw})
	if err := m.prepareSetupAdmission(ctx, write, slot, prepared, &live); err != nil {
		cancel()
		return seam.LocalModelSnapshot{}, m.setupStorageRefused("prepare_candidate", err)
	}
	mayHaveAttempted, workerReserved, workerStarted := false, false, false
	defer func() {
		if recover() == nil {
			return
		}
		// A writer may have published its deferred notification before the
		// panic. Flush it after retaining the attempt, even if an observer
		// panics while the unconfirmed state is being published.
		defer func() { _ = write.notifyOnce() }()
		if mayHaveAttempted && !workerStarted {
			// Retain the exact attempt before any observer can see the panic.
			// A publication that reserved a worker but never launched it must
			// also balance that reservation; no external effect is started.
			transferred = true
			retainScope = true
			if workerReserved {
				m.wg.Done()
			}
			m.retainUncertainSetupAdmission(op, prepared, write, slot)
		}
		m.log.Error("onboarding setup admission outcome is unconfirmed after panic", "module", "onboarding.local", "operation_id", commandID, "cause_type", "persistence_unconfirmed")
		result = seam.LocalModelSnapshot{}
		resultErr = setupAdmissionUnconfirmed()
	}()
	mayHaveAttempted = true
	created, attempted, err := write.create(ctx, m.log)
	mayHaveAttempted = attempted
	if noticeErr := write.notifyOnce(); noticeErr != nil {
		err = noticeErr
	}
	if err != nil {
		if attempted {
			transferred = true
			retainScope = true
			m.retainUncertainSetupAdmission(op, prepared, write, slot)
			return seam.LocalModelSnapshot{}, &Error{Cause: "persistence_unconfirmed", Message: "Setup admission could not be confirmed; check the original operation."}
		}
		noAttempt = true
		cancel()
		if ctx.Err() != nil {
			return seam.LocalModelSnapshot{}, ctx.Err()
		}
		return seam.LocalModelSnapshot{}, m.setupStorageRefused("create", err)
	}
	if !created {
		cancel()
		existing, _, readErr := store.ReadRetained(jobID)
		if readErr != nil {
			return seam.LocalModelSnapshot{}, m.setupStorageRefused("read_after_conflict", readErr)
		}
		retained, readErr := decodeSetupJob(existing)
		if readErr != nil || retained.PrincipalID != principal || retained.CommandID != commandID || retained.Consent.toSeam() != consent {
			return seam.LocalModelSnapshot{}, &Error{Cause: "target_mismatch", Message: "The setup command has different approval details."}
		}
		return m.readSetupForPrincipalOwned(ctx, principal, commandID)
	}
	if err := write.confirm(ctx, store); err != nil {
		transferred = true
		retainScope = true
		m.retainUncertainSetupAdmission(op, prepared, write, slot)
		return seam.LocalModelSnapshot{}, &Error{Cause: "persistence_unconfirmed", Message: "Setup was recorded but could not be confirmed; check the original operation."}
	}
	accepted, published := m.publishSetupAdmission(ctx, op, slot, write, live, &workerReserved)
	if !published {
		transferred = true
		retainScope = true
		m.retainUncertainSetupAdmission(op, prepared, write, slot)
		return seam.LocalModelSnapshot{}, &Error{Cause: "persistence_unconfirmed", Message: "Setup was recorded but its current owner could not be confirmed."}
	}
	retainScope = true
	go m.runEmbeddingSetup(op)
	workerStarted = true
	// The accepted operation owns its lease independently of the observation
	// pin. Release that pin without waiting for the Jobs placement mutex; if it
	// is busy, the reserved slot retains the exact pin for another attempt.
	transferred = true
	m.handoffSetupPinRelease(slot, write)
	m.log.Info("onboarding Ollama embedding setup accepted", "operation_id", commandID, "config_revision", revision)
	// Admission is already durable. Return the exact accepted observation rather
	// than re-reading a worker whose progress can change while the read runs.
	m.changedOperation(op)
	return seam.LocalModelSnapshot{SchemaVersion: seam.OnboardingLocalModelsSchema, ConfigRevision: revision,
		Endpoint: endpoint, Models: []seam.LocalModel{}, Operation: &accepted}, nil
}
