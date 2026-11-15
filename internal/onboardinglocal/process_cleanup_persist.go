package onboardinglocal

// A diagnostic or persistence callback may panic after the original status
// writer was entered. Its exact attempt remains owned by persistSetup; the
// cleanup worker must still publish a completed-unconfirmed task.
func (m *Manager) persistOwnedCleanup(op *operation) (err error, panicked bool) {
	defer func() {
		if recover() != nil {
			err = &Error{Cause: "persistence_unconfirmed", Message: "The owned process cleanup status remains unconfirmed."}
			panicked = true
		}
	}()
	return m.persistSetup(op), false
}

func (m *Manager) notifyOwnedCleanupPersistence(op *operation, panicked bool) {
	defer func() { _ = recover() }()
	if op != nil {
		m.changedOperation(op)
	}
	m.log.Warn("onboarding owned process cleanup status remains unconfirmed", "module", "onboarding.local", "operation_id", operationID(op), "cause_type", "persistence_unconfirmed", "callback_panic", panicked, "resource_retained", true)
}

func (m *Manager) logOwnedCleanupUnconfirmed(op *operation, result ownedProcessCleanupResult, noRepeat bool) {
	defer func() { _ = recover() }()
	m.log.Warn("onboarding owned process cleanup remains unconfirmed", "module", "onboarding.local", "operation_id", operationID(op),
		"cause_type", "process_cleanup_unconfirmed", "handle_panic", result.panicked, "no_repeat", noRepeat, "phase", result.phase, "close_succeeded", result.closeSucceeded, "close_error", result.closeErr != nil, "observation_error", result.observeErr != nil,
		"root_exited", result.exit.RootExited, "group_empty", result.exit.GroupEmpty)
}

func (m *Manager) logOwnedCleanupObserved(op *operation) {
	defer func() { _ = recover() }()
	m.log.Info("onboarding owned process cleanup observed", "module", "onboarding.local", "operation_id", op.id, "root_exited", true, "group_empty", true)
}
