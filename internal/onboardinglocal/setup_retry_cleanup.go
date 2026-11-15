package onboardinglocal

// clearReconciledCleanupCauseLocked may clear only the unchanged view that
// retry itself synthesized, and only after all other cleanup obligations are
// absent. m.mu is held; a later save records the resulting state.
func (m *Manager) clearReconciledCleanupCauseLocked(op *operation) bool {
	if op.setupReconciledView == nil || op.view != *op.setupReconciledView || op.view.Cause != "process_cleanup_unconfirmed" || op.effectAdmitted || op.cleanupProducers != 0 || op.launchProducers != 0 {
		return false
	}
	for process := range m.pendingProcesses {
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
	for _, resource := range op.setupResources {
		if resource.State != "released" && resource.State != "not_created" {
			return false
		}
	}
	op.view.Cause = "outcome_unknown"
	if op.cancelRequested {
		op.view.Cause = "cancel_requested"
		if m.ctx.Err() != nil {
			op.view.Cause = "host_shutdown"
		}
	}
	op.view.ObservedAt = now()
	op.setupReconciledView = nil
	m.bumpSetupProjection()
	return true
}
