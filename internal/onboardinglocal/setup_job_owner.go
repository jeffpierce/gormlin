package onboardinglocal

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.OnboardingEmbeddingSetupOwner = (*Manager)(nil)

// SetSetupJobStore binds the existing jobs home before setup is published.
// There is no implicit transient fallback for a production setup command.
func (m *Manager) SetSetupJobStore(store *jobfiles.Store) error {
	if store == nil {
		return errors.New("embedding setup jobs are unavailable")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.setupAdmission || m.setupJobs != nil {
		return errors.New("embedding setup job owner is already bound or closing")
	}
	for _, op := range m.ops {
		if op.kind == "embedding_setup" {
			return errors.New("embedding setup was already admitted")
		}
	}
	m.setupJobs = store
	return nil
}

// EnableSetupJobLifecycle is called only after the shared lifecycle owner has
// registered this kind, its principal reader and deletion guard.
func (m *Manager) EnableSetupJobLifecycle() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.setupJobs == nil {
		return errors.New("embedding setup job lifecycle is unavailable")
	}
	m.setupLifecycleReady = true
	return nil
}

// setupCleanupUnconfirmedLocked distinguishes healthy owned work from a
// pending/unknown termination or staging cleanup. m.mu must be held.
func (m *Manager) setupCleanupUnconfirmedLocked(op *operation) bool {
	if op.cleanupProducers != 0 {
		return true
	}
	if op.view.Cause == "process_cleanup_unconfirmed" {
		return true
	}
	for process := range m.pendingProcesses {
		if m.processOperations[process] == op {
			return true
		}
	}
	for launch := range m.launches {
		if launch.op == op && (launch.unknown || op.cancelRequested || m.closed) {
			return true
		}
	}
	for _, owner := range m.retainedPaths {
		if owner == op {
			return true
		}
	}
	return false
}

// A job owner lease survives the worker while exact process or staging cleanup
// remains outstanding. Each completion path calls this after its own final work.
func (m *Manager) maybeReleaseSetupLease(op *operation) {
	m.releaseSetupLease(op, true)
}

// releaseSetupLease never waits on Jobs. Lifecycle callers suppress callbacks
// until their placement/delete locks have been released.
func (m *Manager) releaseSetupLease(op *operation, notify bool) {
	if op == nil {
		return
	}
	m.mu.Lock()
	if op.setupLease == nil {
		m.mu.Unlock()
		return
	}
	if op.setupLease.releasing {
		m.mu.Unlock()
		return
	}
	if !m.setupLeaseRetirableLocked(op) {
		m.mu.Unlock()
		return
	}
	release := op.setupLease
	release.releasing = true
	m.mu.Unlock()
	transferred, releaseErr := release.transferRelease()
	finished := transferred && releaseErr == nil
	m.mu.Lock()
	closed := m.closed
	retired := false
	if op.setupLease == release {
		release.releasing = false
		if finished {
			retired = m.retireDrainedSetupOwnerLocked(op, release, notify)
		}
	}
	m.mu.Unlock()
	if !retired {
		m.wakeSetupReleaseWatcher()
	}
	if !retired && closed && notify {
		m.log.Warn("onboarding setup owner lease remains pending after shutdown", "module", "onboarding.local", "cause_type", "setup_release_pending", "resource_retained", true)
	}
	if retired {
		m.wakeExistingSetupReleaseWatcher()
		m.tryFinishStateProducers()
	}
}

// retireDrainedSetupOwnerLocked publishes the final exact-scope mark before
// dropping its producer lease. Mark/Release are atomic and invoke no sink.
func (m *Manager) retireDrainedSetupOwnerLocked(op *operation, owner *setupOwnerLease, notify bool) bool {
	if op == nil || op.kind != "embedding_setup" || op.setupJobID == "" || m.ops[op.setupJobID] != op ||
		op.setupLease != owner || op.stateScope == nil || !m.setupLeaseRetirableLocked(op) ||
		!setupAdmissionReleaseMatches(op, owner) || !setupReleaseDone(op.setupAdmissionRelease) {
		return false
	}
	if notify && !op.stateScope.Mark() {
		return false
	}
	op.setupLease = nil
	m.bumpSetupProjection()
	m.retireSetupReleaseTicketLocked(owner.ticket)
	op.stateScope.Release()
	return true
}

// setupAdmissionReleaseMatches retains the original pin identity even after
// its watcher credit has been reclaimed. The owner ticket still refers to
// the admission slot, so a recycled ticket or reservation cannot qualify it.
// The caller holds m.mu.
func setupAdmissionReleaseMatches(op *operation, owner *setupOwnerLease) bool {
	if op == nil || owner == nil || owner.ticket == nil || owner.ticket.slot == nil || op.setupAdmissionRelease == nil {
		return false
	}
	slot := owner.ticket.slot
	return slot.ownerTicket == owner.ticket && slot.ticket != nil && slot.ticket.slot == slot &&
		slot.ticket.op == op && slot.reservation == op.setupAdmissionRelease && slot.ticket.reservation == op.setupAdmissionRelease
}

// setupLeaseRetirableLocked checks the complete owner obligation set. The
// completion observer uses the same predicate before retiring a drained slot.
func (m *Manager) setupLeaseRetirableLocked(op *operation) bool {
	if op.stateAdmissionActive || op.stateUsers != 0 || op.setupCancelPending != 0 || op.cleanupProducers != 0 || op.launchProducers != 0 || op.setupAggregateDirty || op.setupAggregateFence != nil || op.setupPersistError || op.setupReconciling || op.setupStatusPreparations != 0 || op.setupStatusAttempt != nil || op.setupAdmissionPin != nil || m.hasSetupStageOwnershipLocked(op) {
		return false
	}
	for _, resource := range op.setupResources {
		if (resource.Path != "" && m.setupStageHandles[resource.Path] != nil) || (resource.State != "released" && resource.State != "not_created") {
			return false
		}
	}
	select {
	case <-op.done:
	default:
		return false
	}
	for process := range m.ownedProcesses {
		if m.processOperations[process] == op {
			return false
		}
	}
	for process := range m.cleanupAttempts {
		if m.processOperations[process] == op {
			return false
		}
	}
	if m.hasLaunchForLocked(op) {
		return false
	}
	for _, owner := range m.retainedPaths {
		if owner == op {
			return false
		}
	}
	for _, task := range m.pathAttempts {
		if task.owner == op {
			return false
		}
	}
	return true
}
