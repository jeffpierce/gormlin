package onboardinglocal

import "github.com/jeffpierce/gormlin/internal/seam"

// Caller holds m.mu. The exact per-resource release was durably confirmed
// while this task and handle remained owned. A later owner status save must
// reconcile the aggregate; until then its scope and lease remain retained.
func (m *Manager) publishOwnedCleanupAfterSaveLocked(op *operation, process seam.JobProcess, task *ownedCleanupAttempt, exit seam.JobProcessExit) bool {
	if m.cleanupAttempts[process] != task || m.processOperations[process] != op {
		return false
	}
	if _, ok := m.ownedProcesses[process]; !ok {
		return false
	}
	if _, ok := m.pendingProcesses[process]; !ok {
		return false
	}
	if op != nil {
		if op.settledProcesses == nil {
			op.settledProcesses = make(map[seam.JobProcess]seam.JobProcessExit)
		}
		op.settledProcesses[process] = exit
		if op.process == process {
			op.process = nil
		}
	}
	delete(m.ownedProcesses, process)
	delete(m.pendingProcesses, process)
	if op != nil && op.view.Cause == "process_cleanup_unconfirmed" && !m.otherSetupCleanupLocked(op) {
		op.view.Cause = op.cleanupPreviousCause
		if op.cancelRequested {
			op.view.Cause = "cancel_requested"
			if m.ctx != nil && m.ctx.Err() != nil {
				op.view.Cause = "host_shutdown"
			}
		}
		op.view.ObservedAt = now()
	}
	if op != nil {
		m.changedOperation(op)
	}
	m.bumpSetupProjection()
	return true
}

func (m *Manager) otherSetupCleanupLocked(op *operation) bool {
	if op.cleanupProducers > 1 {
		return true
	}
	if m.hasLaunchForLocked(op) {
		return true
	}
	for other := range m.pendingProcesses {
		if m.processOperations[other] == op {
			return true
		}
	}
	for _, owner := range m.retainedPaths {
		if owner == op {
			return true
		}
	}
	for _, resource := range op.setupResources {
		if resource.State != "released" && resource.State != "not_created" {
			return true
		}
	}
	return false
}
