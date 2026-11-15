package onboardinglocal

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// One check worker is retained until its handle observation actually returns.
// Its result is a live fact, never proof that Close released the handle.
const setupCleanupCheckWait = 4 * time.Second

type ownedCleanupCheck struct {
	principal                  seam.OpaqueID
	jobID, resourceID, version string
	op                         *operation
	process                    seam.JobProcess
	cleanup                    *ownedCleanupAttempt
	state                      string
	exit                       seam.JobProcessExit
}

type ownedCleanupCheckView struct {
	available              bool
	state                  string
	rootExited, groupEmpty bool
}

type cleanupCheckResult struct {
	row seam.LocalModelSetupJob
	err error
}

// CheckOwnedProcessCleanup only observes the exact live handle. It never
// invokes Terminate or Close and cannot establish native handle release.
func (m *Manager) CheckOwnedProcessCleanup(ctx context.Context, principal seam.OpaqueID, jobID, resourceID, version string) (seam.LocalModelSetupJob, error) {
	if ctx == nil || principal == "" || jobID == "" || invalidToken(resourceID, 64) || len(version) != 64 {
		return seam.LocalModelSetupJob{}, unavailableSetupJob()
	}
	if err := ctx.Err(); err != nil {
		return seam.LocalModelSetupJob{}, err
	}
	check := &ownedCleanupCheck{principal: principal, jobID: jobID, resourceID: resourceID, version: version, state: "checking"}
	m.mu.Lock()
	if m.closed || m.setupCleanupCheck != nil {
		m.mu.Unlock()
		return seam.LocalModelSetupJob{}, &Error{Cause: "setup_busy", Message: "A cleanup check is already running or the host is stopping."}
	}
	m.setupCleanupCheck = check
	m.bumpSetupProjection()
	m.wg.Add(1)
	m.mu.Unlock()
	m.changedGlobal()
	workerCtx, cancel := context.WithTimeout(ctx, setupCleanupCheckWait)
	defer cancel()
	if m.ctx != nil {
		stop := context.AfterFunc(m.ctx, cancel)
		defer stop()
	}
	results := make(chan cleanupCheckResult, 1)
	go m.runOwnedCleanupCheck(workerCtx, check, results)
	select {
	case result := <-results:
		return result.row, result.err
	case <-workerCtx.Done():
		return seam.LocalModelSetupJob{}, &Error{Cause: "cleanup_check_unconfirmed", Message: "The cleanup check is unconfirmed. Refresh this setup job before checking again."}
	}
}

func (m *Manager) runOwnedCleanupCheck(ctx context.Context, check *ownedCleanupCheck, results chan<- cleanupCheckResult) {
	defer m.wg.Done()
	result := cleanupCheckResult{}
	defer func() {
		if recover() != nil {
			result = cleanupCheckResult{err: &Error{Cause: "cleanup_check_unconfirmed", Message: "The cleanup check is unconfirmed. Refresh this setup job."}}
			m.finishOwnedCleanupCheck(check, seam.JobProcessExit{}, false)
		}
		m.releaseOwnedCleanupCheck(check)
		results <- result
	}()
	view, err := m.ReadSetupJob(ctx, check.principal, check.jobID)
	if err != nil {
		m.finishOwnedCleanupCheck(check, seam.JobProcessExit{}, false)
		result.err = err
		return
	}
	if view.Archived || view.Version != check.version {
		m.finishOwnedCleanupCheck(check, seam.JobProcessExit{}, false)
		result.err = &Error{Cause: "target_mismatch", Message: "The setup job changed. Refresh before checking cleanup."}
		return
	}
	qualified := false
	for _, resource := range view.Resources {
		if resource.ID == check.resourceID && resource.Kind == "process" {
			qualified = true
			break
		}
	}
	if !qualified {
		m.finishOwnedCleanupCheck(check, seam.JobProcessExit{}, false)
		result.err = &Error{Cause: "cleanup_check_unavailable", Message: "The selected process is not in this setup job."}
		return
	}
	m.mu.Lock()
	op, process, cleanup := m.ownedCleanupForCheckLocked(check.principal, check.jobID, check.resourceID)
	if m.closed || op == nil || m.setupCleanupCheck != check || ctx.Err() != nil {
		m.mu.Unlock()
		m.finishOwnedCleanupCheck(check, seam.JobProcessExit{}, false)
		result.err = &Error{Cause: "cleanup_check_unavailable", Message: "The original owned process cleanup cannot be checked now."}
		return
	}
	check.op, check.process, check.cleanup = op, process, cleanup
	cleanup.check = check
	op.stateUsers++
	m.bumpSetupProjection()
	m.changedOperation(op)
	m.mu.Unlock()
	exit, observeErr := seam.ObserveJobCleanup(ctx, process)
	if observeErr != nil {
		m.finishOwnedCleanupCheck(check, exit, false)
		result.err = &Error{Cause: "cleanup_check_unconfirmed", Message: "The owned process observation is unconfirmed; cleanup still needs review."}
		return
	}
	view, err = m.ReadSetupJob(context.Background(), check.principal, check.jobID)
	if err != nil || view.Version != check.version {
		m.finishOwnedCleanupCheck(check, exit, false)
		result.err = &Error{Cause: "target_mismatch", Message: "The setup job changed. Refresh to see its current cleanup state."}
		return
	}
	if cleanup.closeSucceeded && exit.RootExited && exit.GroupEmpty {
		if err = m.confirmObservedProcessCleanup(ctx, check, exit); err != nil {
			m.finishOwnedCleanupCheck(check, exit, false)
			result.err = err
			return
		}
		view, err = m.ReadSetupJob(context.Background(), check.principal, check.jobID)
		if err != nil {
			result.err = err
			return
		}
	} else {
		m.finishOwnedCleanupCheck(check, exit, true)
	}
	result.row = setupJobWire(view)
}

// Called under m.mu. Duplicate resource mappings and unowned handles are not
// authority to observe any process.
func (m *Manager) ownedCleanupForCheckLocked(principal seam.OpaqueID, jobID, resourceID string) (*operation, seam.JobProcess, *ownedCleanupAttempt) {
	op := m.ops[jobID]
	if op == nil || op.kind != "embedding_setup" || op.principalID != principal || op.setupJobID != jobID || setupJobID(principal, op.id) != jobID || op.setupLease == nil || op.setupLease.releasing || op.setupLease.handedOff || op.setupAggregateDirty || op.setupAggregateFence != nil || op.setupPersistError || op.setupReconciling || op.setupStatusPreparations != 0 || op.setupStatusAttempt != nil {
		return nil, nil, nil
	}
	var found seam.JobProcess
	var cleanup *ownedCleanupAttempt
	for process, id := range op.processResources {
		if id != resourceID {
			continue
		}
		if found != nil || m.processOperations[process] != op {
			return nil, nil, nil
		}
		if _, owned := m.ownedProcesses[process]; !owned {
			return nil, nil, nil
		}
		task := m.cleanupAttempts[process]
		if task == nil || (!task.panicked && !task.noRepeat) || task.settled {
			return nil, nil, nil
		}
		select {
		case <-task.done:
		default:
			return nil, nil, nil
		}
		found, cleanup = process, task
	}
	if found == nil {
		return nil, nil, nil
	}
	return op, found, cleanup
}

func (m *Manager) finishOwnedCleanupCheck(check *ownedCleanupCheck, exit seam.JobProcessExit, observed bool) {
	m.mu.Lock()
	if m.setupCleanupCheck != check {
		m.mu.Unlock()
		return
	}
	if check.op != nil {
		op, process, cleanup := m.ownedCleanupForCheckLocked(check.principal, check.jobID, check.resourceID)
		if op == check.op && process == check.process && cleanup == check.cleanup && cleanup.check == check {
			check.state = "unconfirmed"
			if observed {
				check.state, check.exit = "observed", exit
			}
			m.bumpSetupProjection()
			m.changedOperation(op)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) releaseOwnedCleanupCheck(check *ownedCleanupCheck) {
	m.mu.Lock()
	if m.setupCleanupCheck != check {
		m.mu.Unlock()
		return
	}
	if check.op != nil {
		check.op.stateUsers--
	}
	m.setupCleanupCheck = nil
	m.bumpSetupProjection()
	m.mu.Unlock()
	m.changedGlobal()
	if check.op != nil {
		m.maybeReleaseSetupLease(check.op)
	}
}
