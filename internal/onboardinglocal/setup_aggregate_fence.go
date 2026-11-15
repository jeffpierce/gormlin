package onboardinglocal

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// One token owns a single quiescent operation until its exact pinned status
// candidate is confirmed or retained for explicit reconciliation.
type setupAggregateFence struct {
	op                       *operation
	check                    *ownedCleanupCheck
	process                  seam.JobProcess
	task                     *ownedCleanupAttempt
	lease                    *setupOwnerLease
	exit                     seam.JobProcessExit
	revision                 uint64
	original                 seam.LocalModelOperation
	candidate                seam.LocalModelOperation
	cancelRequested          bool
	effectPhase, effectState string
}

// Caller holds m.mu. No outstanding producer is allowed to cross this fence;
// already-entered external work is never rejected or discarded.
func (m *Manager) reserveSetupAggregateFenceLocked(check *ownedCleanupCheck, exit seam.JobProcessExit) *setupAggregateFence {
	op, process, task := m.ownedCleanupForCheckLocked(check.principal, check.jobID, check.resourceID)
	if m.closed || m.setupCleanupCheck != check || op == nil || op != check.op || process != check.process || task != check.cleanup || task.check != check || !task.closeSucceeded || !exit.RootExited || !exit.GroupEmpty || op.setupAggregateFence != nil || op.stateUsers != 1 || op.cleanupProducers != 0 || op.launchProducers != 0 || op.effectAdmitted || op.setupAggregateDirty || op.setupPersistError || op.setupStatusPreparations != 0 || op.setupStatusAttempt != nil || op.setupReconciling || op.setupResourceRevision != op.setupResourcePersisted || m.hasSetupStageOwnershipLocked(op) {
		return nil
	}
	select {
	case <-op.done:
	default:
		return nil
	}
	if op.view.Status != seam.LocalModelSucceeded && op.view.Status != seam.LocalModelFailed && op.view.Status != seam.LocalModelCancelled && op.view.Status != seam.LocalModelInterrupted {
		return nil
	}
	if (op.effectPhase == "install" || op.effectPhase == "start") && op.effectState == "intent" {
		return nil
	}
	for launch := range m.launches {
		if launch.op == op {
			return nil
		}
	}
	for other := range m.ownedProcesses {
		if other != process && m.processOperations[other] == op {
			return nil
		}
	}
	for other := range m.pendingProcesses {
		if other != process && m.processOperations[other] == op {
			return nil
		}
	}
	for other := range m.cleanupAttempts {
		if other != process && m.processOperations[other] == op {
			return nil
		}
	}
	for _, owner := range m.retainedPaths {
		if owner == op {
			return nil
		}
	}
	for _, pathTask := range m.pathAttempts {
		if pathTask.owner == op {
			return nil
		}
	}
	found := false
	for _, resource := range op.setupResources {
		if resource.Path != "" && m.setupStageHandles[resource.Path] != nil {
			return nil
		}
		if resource.ID == check.resourceID && resource.Kind == "process" && resource.State == "released" && !found {
			found = true
			continue
		}
		if resource.ID == check.resourceID || (resource.State != "released" && resource.State != "not_created") {
			return nil
		}
	}
	if !found {
		return nil
	}
	candidate := op.view
	if candidate.Cause == "process_cleanup_unconfirmed" {
		candidate.Cause = op.cleanupPreviousCause
		if candidate.Cause == "process_cleanup_unconfirmed" {
			candidate.Cause = "outcome_unknown"
		}
		if op.cancelRequested {
			candidate.Cause = "cancel_requested"
		}
		candidate.ObservedAt = now()
	}
	f := &setupAggregateFence{op: op, check: check, process: process, task: task, lease: op.setupLease, exit: exit, revision: op.setupResourceRevision, original: op.view, candidate: candidate, cancelRequested: op.cancelRequested, effectPhase: op.effectPhase, effectState: op.effectState}
	op.setupAggregateFence = f
	return f
}

func (f *setupAggregateFence) validLocked(m *Manager, op *operation) bool {
	if f == nil || op == nil || f.op != op || op.setupAggregateFence != f || m.ops[f.check.jobID] != op || op.principalID != f.check.principal || op.setupJobID != f.check.jobID || setupJobID(op.principalID, op.id) != op.setupJobID || op.setupLease != f.lease || f.lease == nil || f.lease.releasing || f.lease.handedOff || op.setupResourceRevision != f.revision || op.view != f.original || op.cancelRequested != f.cancelRequested || op.effectPhase != f.effectPhase || op.effectState != f.effectState || op.cleanupProducers != 0 || op.launchProducers != 0 || op.effectAdmitted || m.processOperations[f.process] != op || op.processResources[f.process] != f.check.resourceID || m.cleanupAttempts[f.process] != f.task || f.task.check != f.check || !f.task.closeSucceeded {
		return false
	}
	if _, ok := m.ownedProcesses[f.process]; !ok {
		return false
	}
	if _, ok := m.pendingProcesses[f.process]; !ok {
		return false
	}
	return true
}

// Called under m.mu and the original Jobs commit guard. Rollback restores the
// exact owner on failed marker resolution; no handle method is invoked.
func (f *setupAggregateFence) publishLocked(m *Manager, op *operation) func() {
	oldView, oldProcess, oldReconciled := op.view, op.process, op.setupReconciledView
	if op.settledProcesses == nil {
		op.settledProcesses = make(map[seam.JobProcess]seam.JobProcessExit)
	}
	oldExit, hadExit := op.settledProcesses[f.process]
	op.settledProcesses[f.process] = f.exit
	if op.process == f.process {
		op.process = nil
	}
	delete(m.pendingProcesses, f.process)
	delete(m.ownedProcesses, f.process)
	delete(m.cleanupAttempts, f.process)
	delete(m.processOperations, f.process)
	delete(op.processResources, f.process)
	op.view = f.candidate
	op.setupReconciledView = nil
	op.setupAggregateFence = nil
	return func() {
		op.view, op.process, op.setupReconciledView = oldView, oldProcess, oldReconciled
		if hadExit {
			op.settledProcesses[f.process] = oldExit
		} else {
			delete(op.settledProcesses, f.process)
		}
		m.pendingProcesses[f.process] = struct{}{}
		m.ownedProcesses[f.process] = struct{}{}
		m.cleanupAttempts[f.process] = f.task
		m.processOperations[f.process] = op
		op.processResources[f.process] = f.check.resourceID
		op.setupAggregateFence = f
	}
}

func (m *Manager) promoteObservedAggregate(ctx context.Context, check *ownedCleanupCheck, exit seam.JobProcessExit) error {
	view, err := m.ReadSetupJob(ctx, check.principal, check.jobID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	f := m.reserveSetupAggregateFenceLocked(check, exit)
	m.mu.Unlock()
	if f == nil {
		return nil
	} // Other obligations retain the earlier per-resource fact.
	err = m.persistSetupFenced(ctx, f.op, view.Version, f, false)
	if err != nil {
		m.mu.Lock()
		released := false
		if f.op.setupAggregateFence == f && f.op.setupStatusAttempt == nil {
			f.op.setupAggregateFence = nil
			released = true
		}
		m.mu.Unlock()
		if released {
			m.continuePendingSetupCancel(f.op)
		}
		return err
	}
	m.mu.Lock()
	remaining := f.op.setupAggregateFence == f
	m.mu.Unlock()
	if remaining {
		return errors.New("setup aggregate publication remains unconfirmed")
	}
	return nil
}
