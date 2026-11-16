package onboardinglocal

// tryFinishStateProducers seals the literal-empty producer only when Close
// has fenced admissions and no tracked owner can issue another notification.
// Unknown or blocked cleanup deliberately leaves it open and observable.
func (m *Manager) tryFinishStateProducers() {
	m.mu.Lock()
	if !m.closed || !m.wgWaitStarted || m.stateProducersFinished {
		m.mu.Unlock()
		return
	}
	select {
	case <-m.wgDone:
	default:
		m.mu.Unlock()
		return
	}
	if m.stateProducerBlockerLocked() != "" {
		m.mu.Unlock()
		return
	}
	m.stateProducersFinished = true
	m.mu.Unlock()
	m.stateDelivery.FinishProducers()
}

// stateProducerBlockerLocked names the first owner that can still issue a
// state notification, or "" when none remains. m.mu must be held.
func (m *Manager) stateProducerBlockerLocked() string {
	if !m.closed || !m.wgWaitStarted {
		return "shutdown_not_started"
	}
	select {
	case <-m.wgDone:
	default:
		return "owned_work_running"
	}
	switch {
	case m.setupAdmission:
		return "setup_admission"
	case m.setupPinRelease != nil:
		return "setup_pin_release"
	case m.setupReleaseWatcher != nil:
		return "setup_release_watcher"
	case m.setupReleaseReconciling != 0:
		return "setup_release_reconciling"
	case len(m.setupAuxHandoffs) != 0:
		return "setup_aux_handoffs"
	case len(m.setupColdAttempts) != 0 || len(m.setupRecoveries) != 0:
		return "setup_recoveries"
	case len(m.ownedProcesses) != 0 || len(m.pendingProcesses) != 0 || len(m.cleanupAttempts) != 0 || len(m.launches) != 0:
		return "owned_processes"
	case len(m.retainedPaths) != 0 || len(m.pathCleanup) != 0 || len(m.pathAttempts) != 0 || len(m.setupStageHandles) != 0 || m.hasPendingSetupStageOwnershipLocked():
		return "staging_paths"
	}
	for _, op := range m.ops {
		if op == nil {
			continue
		}
		switch {
		case op.setupLease != nil:
			return "setup_owner_lease"
		case op.stateAdmissionActive || op.stateUsers != 0 || op.setupCancelPending != 0:
			return "setup_state_users"
		case op.cleanupProducers != 0 || op.launchProducers != 0:
			return "setup_cleanup_producers"
		case op.setupAggregateDirty || op.setupAggregateFence != nil || op.setupAdmissionPin != nil:
			return "setup_aggregate_pending"
		case op.setupStatusAttempt != nil || op.setupStatusPreparations != 0 || op.setupReconciling:
			return "setup_status_write"
		}
	}
	return ""
}
