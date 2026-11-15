package onboardinglocal

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (m *Manager) runProcessCleanup(task *ownedCleanupAttempt, op *operation, process seam.JobProcess, terminate bool) {
	defer m.tryFinishStateProducers()
	producerPending := op != nil
	defer func() {
		if producerPending {
			m.mu.Lock()
			op.cleanupProducers--
			m.mu.Unlock()
			m.maybeReleaseSetupLease(op)
		}
	}()
	result := callOwnedProcessCleanup(process, terminate)
	terminateErr, closeErr, observeErr, exit := result.terminateErr, result.closeErr, result.observeErr, result.exit
	settled := !result.panicked && closeErr == nil && observeErr == nil && exit.RootExited && exit.GroupEmpty
	noRepeat := !settled && (result.panicked || errors.Is(terminateErr, seam.ErrJobProcessTerminateUnconfirmed) || errors.Is(closeErr, seam.ErrJobProcessTerminateUnconfirmed) || errors.Is(observeErr, seam.ErrJobProcessTerminateUnconfirmed) || seam.JobCleanupUnobservable(closeErr) || seam.JobCleanupUnobservable(observeErr))
	var cleanupErr error
	if !settled {
		cleanupErr = errors.Join(terminateErr, closeErr, observeErr)
		if result.panicked {
			cleanupErr = errors.Join(cleanupErr, errors.New("owned process cleanup outcome is unconfirmed after a handle panic"))
		}
		if cleanupErr == nil {
			cleanupErr = errors.New("owned process group remains unconfirmed")
		}
	}
	// The exact handle and pending task remain owned while the release fact is
	// saved. In particular, path cleanup cannot pass the live-owner gate here.
	m.mu.Lock()
	changed := false
	if op != nil {
		id := op.processResources[process]
		for i := range op.setupResources {
			if id != "" && op.setupResources[i].ID == id {
				if settled {
					op.setupResources[i].State = "released"
				} else {
					op.setupResources[i].State = "unconfirmed"
				}
				op.setupResourceRevision++
				break
			}
		}
		if !settled {
			if op.view.Cause != "process_cleanup_unconfirmed" {
				op.cleanupPreviousCause = op.view.Cause
			}
			op.view.Cause, op.view.ObservedAt = "process_cleanup_unconfirmed", now()
			changed = true
		}
	}
	m.bumpSetupProjection()
	if changed {
		m.changedOperation(op)
	}
	m.mu.Unlock()
	persistErr, persistPanicked := m.persistOwnedCleanup(op)
	if settled && persistErr == nil {
		m.mu.Lock()
		staged := m.publishOwnedCleanupAfterSaveLocked(op, process, task, exit)
		m.mu.Unlock()
		if !staged {
			persistErr = &Error{Cause: "persistence_unconfirmed", Message: "The owned process cleanup changed before confirmation."}
		}
	}
	m.mu.Lock()
	if persistErr != nil {
		noRepeat = true
		if m.cleanupAttempts[process] == task && m.processOperations[process] == op {
			m.ownedProcesses[process] = struct{}{}
			m.pendingProcesses[process] = struct{}{}
			if op != nil {
				if op.view.Cause != "process_cleanup_unconfirmed" {
					op.cleanupPreviousCause = op.view.Cause
				}
				op.view.Cause, op.view.ObservedAt = "process_cleanup_unconfirmed", now()
				op.setupPersistError = true
			}
			m.bumpSetupProjection()
		}
	}
	task.exit, task.err, task.settled = exit, errors.Join(cleanupErr, terminateErr, persistErr), settled && persistErr == nil
	task.panicked = result.panicked
	task.noRepeat = noRepeat
	task.phase, task.closeSucceeded = result.phase, result.closeSucceeded
	if settled && persistErr == nil {
		delete(m.processOperations, process)
		if op != nil {
			delete(op.processResources, process)
		}
	}
	if !noRepeat {
		delete(m.cleanupAttempts, process)
	}
	if producerPending {
		op.cleanupProducers--
		producerPending = false
		if settled && persistErr == nil && op.kind == "embedding_setup" && op.setupJobID != "" {
			if op.setupAggregateRevision != ^uint64(0) {
				op.setupAggregateRevision++
			}
			op.setupAggregateDirty = true
		}
		m.bumpSetupProjection()
		m.changedOperation(op)
	}
	close(task.done)
	m.mu.Unlock()
	if persistErr != nil {
		m.notifyOwnedCleanupPersistence(op, persistPanicked)
	}
	if !settled {
		m.logOwnedCleanupUnconfirmed(op, result, noRepeat)
	} else if persistErr == nil && op != nil {
		m.logOwnedCleanupObserved(op)
		m.retryRetainedPathsFor(context.Background(), op)
	}
	m.maybeReleaseSetupLease(op)
}
