package onboardinglocal

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An attempt remains reachable through the Manager for as long as any handle
// method is blocked. Every observer joins this same attempt, never a new waiter
// or replacement process. Once it finishes unsuccessfully an explicit retry may
// start a new attempt, except after a handle panic: that outcome is unknown, so
// the completed task remains retained and later callers join it without retry.
type ownedCleanupAttempt struct {
	done           chan struct{}
	process        seam.JobProcess
	exit           seam.JobProcessExit
	err            error
	settled        bool
	panicked       bool
	noRepeat       bool
	phase          string
	closeSucceeded bool
	check          *ownedCleanupCheck
}

func (m *Manager) beginProcessCleanup(op *operation, process seam.JobProcess, terminate bool) (*ownedCleanupAttempt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.beginProcessCleanupLocked(op, process, terminate)
}

func (m *Manager) beginProcessCleanupLocked(op *operation, process seam.JobProcess, terminate bool) (*ownedCleanupAttempt, error) {
	if task := m.cleanupAttempts[process]; task != nil {
		return task, nil
	}
	if op == nil {
		op = m.processOperations[process]
	}
	if op != nil && op.setupAggregateFence != nil {
		return nil, errors.New("setup cleanup is being confirmed")
	}
	if op != nil {
		if prior, ok := op.settledProcesses[process]; ok {
			task := &ownedCleanupAttempt{done: make(chan struct{}), exit: prior, settled: !op.setupPersistError}
			if op.setupPersistError {
				task.err = &Error{Cause: "persistence_unconfirmed", Message: "The observed process cleanup could not be saved."}
			}
			close(task.done)
			return task, nil
		}
	}
	if _, owned := m.ownedProcesses[process]; !owned {
		return nil, errors.New("owned process cleanup was not observed")
	}
	if m.cleanupAttempts == nil {
		m.cleanupAttempts = make(map[seam.JobProcess]*ownedCleanupAttempt)
	}
	task := &ownedCleanupAttempt{done: make(chan struct{}), process: process}
	m.cleanupAttempts[process] = task
	if op != nil {
		op.cleanupProducers++
	}
	m.pendingProcesses[process] = struct{}{}
	m.bumpSetupProjection()
	go m.runProcessCleanup(task, op, process, terminate)
	return task, nil
}

func (m *Manager) markProcessCleanupUnconfirmed(op *operation, task *ownedCleanupAttempt) bool {
	m.mu.Lock()
	if m.cleanupAttempts[task.process] != task {
		m.mu.Unlock()
		return false
	}
	if op == nil {
		m.mu.Unlock()
		return true
	}
	if op.view.Cause != "process_cleanup_unconfirmed" {
		op.cleanupPreviousCause = op.view.Cause
		op.view.Cause, op.view.ObservedAt = "process_cleanup_unconfirmed", now()
		m.bumpSetupProjection()
		m.changedOperation(op)
	}
	m.mu.Unlock()
	return true
}

func (m *Manager) waitProcessCleanup(ctx context.Context, task *ownedCleanupAttempt, op *operation) (seam.JobProcessExit, error, bool) {
	select {
	case <-task.done:
		return task.exit, task.err, task.settled
	default:
	}
	select {
	case <-task.done:
		return task.exit, task.err, task.settled
	case <-ctx.Done():
		// A completion concurrent with the deadline wins if already published.
		select {
		case <-task.done:
			return task.exit, task.err, task.settled
		default:
		}
		if !m.markProcessCleanupUnconfirmed(op, task) {
			<-task.done
			return task.exit, task.err, task.settled
		}
		return seam.JobProcessExit{}, errors.Join(&Error{Cause: "process_cleanup_unconfirmed", Message: "The started process cleanup is still unconfirmed."}, ctx.Err()), false
	}
}

func (m *Manager) settleProcessContext(ctx context.Context, op *operation, process seam.JobProcess, terminate bool) (seam.JobProcessExit, error, bool) {
	if process == nil {
		return seam.JobProcessExit{}, nil, true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	task, err := m.beginProcessCleanup(op, process, terminate)
	if err != nil {
		return seam.JobProcessExit{}, err, false
	}
	waitCtx, cancel := context.WithTimeout(ctx, ownedCleanupWait)
	defer cancel()
	return m.waitProcessCleanup(waitCtx, task, op)
}
