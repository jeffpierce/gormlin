package onboardinglocal

// A false attempted result proves that the exact fenced writer was never
// entered. Complete that worker's state transition before waking cancellation;
// an attempted or uncertain write must retain its original pin and candidate.
func (m *Manager) abandonUnattemptedSetupFence(op *operation, attempt *setupStatusAttempt) bool {
	m.mu.Lock()
	if op == nil || attempt == nil || attempt.fence == nil || op.setupStatusAttempt != attempt || op.setupAggregateFence != attempt.fence || attempt.attempted || !attempt.inFlight {
		m.mu.Unlock()
		return false
	}
	valid := attempt.fence.validLocked(m, op)
	attempt.inFlight = false
	op.setupStatusAttempt = nil
	wakeSetupStatusWritersLocked(op)
	op.setupAggregateFence = nil
	if valid {
		op.setupPersistError = false
	}
	m.bumpSetupProjection()
	m.mu.Unlock()
	m.changedOperation(op)
	m.finishSetupAuxPin(attempt.write)
	m.continuePendingSetupCancel(op)
	return true
}
