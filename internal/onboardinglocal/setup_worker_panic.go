package onboardinglocal

// recoverSetupWorkerPanic retains the live owner after an unexpected worker
// failure. An admitted external effect may have happened, so the operation
// remains unconfirmed until its existing recovery path can establish facts.
func (m *Manager) recoverSetupWorkerPanic(op *operation) {
	if recover() == nil {
		return
	}
	m.mu.Lock()
	op.setupWorkerPanicked = true
	op.setupPersistError = true
	if op.effectState == "intent" {
		op.effectState = "unconfirmed"
	}
	op.view.Status, op.view.Cause, op.view.ObservedAt = "interrupted", "persistence_unconfirmed", now()
	m.bumpSetupProjection()
	m.mu.Unlock()
	// A diagnostic sink must not turn a recovered worker panic into another
	// panic before the already-deferred resource cleanup runs.
	func() {
		defer func() { _ = recover() }()
		m.log.Error("onboarding setup worker outcome is unconfirmed after panic", "module", "onboarding.local", "operation_id", op.id, "cause_type", "persistence_unconfirmed")
		m.changedOperation(op)
	}()
}
