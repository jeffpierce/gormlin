package onboardinglocal

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// setupStatusAttempt holds one exact status write until its bytes and
// finalization revision are confirmed. It is guarded by Manager.mu.
type setupStatusAttempt struct {
	write             *setupPinnedAttempt
	expected          jobfiles.Job
	original          seam.LocalModelOperation
	candidate         seam.LocalModelOperation
	cancelRequested   bool
	resourceRevision  uint64
	effectPhase       string
	effectState       string
	cleanup           bool
	atRisk            bool
	reconcile         bool
	inFlight          bool
	attempted         bool
	fence             *setupAggregateFence
	cancelPending     bool
	aggregateDirty    bool
	aggregateRevision uint64
}

// retrySetupStatusAttempt resubmits only a write that Jobs proved never
// entered its writer. An attempted write can only be confirmed, never replayed.
func (m *Manager) retrySetupStatusAttempt(ctx context.Context, op *operation, attempt *setupStatusAttempt) error {
	m.mu.Lock()
	if op.setupStatusAttempt != attempt || attempt.inFlight {
		m.mu.Unlock()
		return errors.New("setup status write is busy")
	}
	needsWrite := !attempt.attempted
	attempt.inFlight = true
	m.bumpSetupProjection()
	m.mu.Unlock()
	m.changedOperation(op)
	defer func() {
		m.mu.Lock()
		changed := false
		if op.setupStatusAttempt == attempt {
			attempt.inFlight = false
			wakeSetupStatusWritersLocked(op)
			m.bumpSetupProjection()
			changed = true
		}
		m.mu.Unlock()
		if changed {
			m.changedOperation(op)
		}
	}()
	if needsWrite {
		// A panic after entering this write leaves its exact outcome unknown;
		// do not let a later retry submit it again without a definite no-attempt.
		m.mu.Lock()
		attempt.attempted = true
		m.mu.Unlock()
		defer func() {
			if p := recover(); p != nil {
				_ = attempt.write.notifyOnce()
				panic(p)
			}
		}()
		matched, attempted, err := attempt.write.write(ctx, attempt.expected)
		m.mu.Lock()
		attempt.attempted = attempted
		m.mu.Unlock()
		if noticeErr := attempt.write.notifyOnce(); noticeErr != nil {
			return noticeErr
		}
		if err != nil {
			return err
		}
		if !attempted || !matched {
			return errors.New("setup status write was not admitted")
		}
	}
	return m.confirmSetupStatusAttempt(ctx, op, attempt)
}

func (m *Manager) confirmSetupStatusAttempt(ctx context.Context, op *operation, attempt *setupStatusAttempt) error {
	m.mu.Lock()
	ready := op.setupStatusAttempt == attempt && attempt.inFlight && attempt.attempted
	m.mu.Unlock()
	if !ready {
		return errors.New("setup status write has not settled")
	}
	store, err := m.readSetupJobStore()
	if err != nil {
		return err
	}
	guard, err := prepareSetupWriteGuard(ctx, store, attempt.write)
	if err != nil {
		return err
	}
	defer guard.close()
	m.mu.Lock()
	if op.setupStatusAttempt != attempt {
		m.mu.Unlock()
		return errors.New("setup status attempt changed")
	}
	if attempt.fence != nil && !attempt.fence.validLocked(m, op) {
		m.mu.Unlock()
		return errors.New("setup aggregate owner changed before confirmation")
	}
	cleanupMarker, err := guard.publish(ctx, func() func() {
		oldPersisted, oldView := op.setupResourcePersisted, op.view
		oldReconciled, oldPersistError, oldAttempt, oldCancelPending, oldAggregateDirty := op.setupReconciledView, op.setupPersistError, op.setupStatusAttempt, op.setupCancelPending, op.setupAggregateDirty
		var rollbackFence func()
		if attempt.fence != nil {
			rollbackFence = attempt.fence.publishLocked(m, op)
		}
		if attempt.resourceRevision > op.setupResourcePersisted {
			op.setupResourcePersisted = attempt.resourceRevision
		}
		cleanup, atRisk := m.setupStatusCleanupLocked(op)
		unchanged := op.view == attempt.original && op.cancelRequested == attempt.cancelRequested && op.setupResourceRevision == attempt.resourceRevision &&
			op.effectPhase == attempt.effectPhase && op.effectState == attempt.effectState && cleanup == attempt.cleanup && atRisk == attempt.atRisk
		if unchanged || attempt.fence != nil {
			if unchanged && attempt.aggregateDirty && op.cleanupProducers == 0 && op.setupAggregateRevision == attempt.aggregateRevision && attempt.aggregateRevision != ^uint64(0) {
				op.setupAggregateDirty = false
			}
			if unchanged && attempt.cancelPending && op.setupCancelPending == 2 {
				op.view = attempt.candidate
				op.setupCancelPending = 0
			}
			if attempt.reconcile {
				op.view = attempt.candidate
				op.setupReconciledView = nil
				if op.view.Cause == "process_cleanup_unconfirmed" {
					copy := op.view
					op.setupReconciledView = &copy
				}
			}
			op.setupPersistError = false
		}
		op.setupStatusAttempt = nil
		wakeSetupStatusWritersLocked(op)
		m.bumpSetupProjection()
		return func() {
			if rollbackFence != nil {
				rollbackFence()
			}
			op.setupResourcePersisted, op.view = oldPersisted, oldView
			op.setupReconciledView, op.setupPersistError, op.setupStatusAttempt, op.setupCancelPending, op.setupAggregateDirty = oldReconciled, oldPersistError, oldAttempt, oldCancelPending, oldAggregateDirty
			m.bumpSetupProjection()
		}
	})
	if err == nil {
		m.releasePersistedStageOwnersLocked(op)
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if cleanupMarker != nil {
		cleanupMarker()
	}
	m.finishSetupAuxPin(attempt.write)
	m.changedOperation(op)
	if attempt.fence != nil {
		m.continuePendingSetupCancel(op)
	}
	return nil
}

// setupStatusCleanupLocked exactly mirrors the facts included in a saved
// status body. m.mu is held, including at finalization publication.
func (m *Manager) setupStatusCleanupLocked(op *operation) (cleanup, atRisk bool) {
	cleanup = m.setupCleanupUnconfirmedLocked(op)
	atRisk = (op.effectPhase == "install" || op.effectPhase == "start") && op.effectState == "intent"
	if op.cleanupProducers != 0 {
		atRisk = true
	}
	for _, resource := range op.setupResources {
		if resource.State != "released" && resource.State != "not_created" {
			atRisk = true
		}
	}
	for process := range m.ownedProcesses {
		if m.processOperations[process] == op {
			atRisk = true
		}
	}
	if m.hasLaunchForLocked(op) {
		atRisk = true
	}
	for _, owner := range m.retainedPaths {
		if owner == op {
			cleanup, atRisk = true, true
		}
	}
	return cleanup, atRisk
}
