package onboardinglocal

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// confirmObservedProcessCleanup saves the per-resource evidence while keeping
// the handle, task, lease and aggregate cleanup obligation retained.
func (m *Manager) confirmObservedProcessCleanup(ctx context.Context, check *ownedCleanupCheck, exit seam.JobProcessExit) error {
	m.mu.Lock()
	op, process, task := m.ownedCleanupForCheckLocked(check.principal, check.jobID, check.resourceID)
	if m.closed || m.setupCleanupCheck != check || op != check.op || process != check.process || task != check.cleanup || task.check != check || !task.closeSucceeded || !exit.RootExited || !exit.GroupEmpty || op.setupPersistError {
		m.mu.Unlock()
		return &Error{Cause: "cleanup_check_unavailable", Message: "The original cleanup owner changed. Refresh before checking again."}
	}
	index := -1
	for i := range op.setupResources {
		if op.setupResources[i].ID == check.resourceID && op.setupResources[i].Kind == "process" {
			if index >= 0 {
				m.mu.Unlock()
				return unavailableSetupJob()
			}
			index = i
		}
	}
	if index < 0 {
		m.mu.Unlock()
		return unavailableSetupJob()
	}
	previous := op.setupResources[index].State
	op.setupResources[index].State = "released"
	op.setupResourceRevision++
	revision := op.setupResourceRevision
	m.bumpSetupProjection()
	m.changedOperation(op)
	m.mu.Unlock()
	saved := false
	defer func() {
		if saved {
			return
		}
		m.mu.Lock()
		if op.setupResourceRevision == revision && index < len(op.setupResources) && op.setupResources[index].ID == check.resourceID && op.setupResources[index].State == "released" {
			op.setupResources[index].State = previous
			op.setupResourceRevision++
			m.bumpSetupProjection()
			m.changedOperation(op)
		}
		m.mu.Unlock()
	}()
	// The original handle and pending task still make the saved aggregate state
	// unconfirmed; only the separately proven resource fact is advanced.
	if err := m.persistSetupExpected(ctx, op, check.version, false); err != nil {
		return err
	}
	saved = true
	return m.promoteObservedAggregate(ctx, check, exit)
}
