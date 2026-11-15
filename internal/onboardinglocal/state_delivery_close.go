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
	if m.setupAdmission || m.setupPinRelease != nil || m.setupReleaseWatcher != nil || m.setupReleaseReconciling != 0 || len(m.setupAuxHandoffs) != 0 ||
		len(m.setupColdAttempts) != 0 || len(m.setupRecoveries) != 0 ||
		len(m.ownedProcesses) != 0 || len(m.pendingProcesses) != 0 || len(m.cleanupAttempts) != 0 ||
		len(m.launches) != 0 || len(m.retainedPaths) != 0 || len(m.pathCleanup) != 0 ||
		len(m.pathAttempts) != 0 || len(m.setupStageHandles) != 0 || m.hasPendingSetupStageOwnershipLocked() {
		m.mu.Unlock()
		return
	}
	for _, op := range m.ops {
		if op != nil && (op.stateAdmissionActive || op.stateUsers != 0 || op.setupCancelPending != 0 || op.cleanupProducers != 0 || op.launchProducers != 0 || op.setupAggregateDirty || op.setupAggregateFence != nil || op.setupLease != nil || op.setupAdmissionPin != nil ||
			op.setupStatusAttempt != nil || op.setupStatusPreparations != 0 || op.setupReconciling) {
			m.mu.Unlock()
			return
		}
	}
	m.stateProducersFinished = true
	m.mu.Unlock()
	m.stateDelivery.FinishProducers()
}
