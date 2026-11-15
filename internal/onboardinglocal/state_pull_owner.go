package onboardinglocal

// Pull completion and a concurrent cancel may both publish a final state.
// The scope remains owned until the worker and every admitted cancel finish.
func (m *Manager) finishPullWorker(op *operation) {
	m.mu.Lock()
	op.pullWorkerFinished = true
	scope := m.pullScopeToReleaseLocked(op)
	m.mu.Unlock()
	if scope != nil {
		scope.Release()
	}
}

func (m *Manager) finishPullCancel(op *operation) {
	m.mu.Lock()
	op.pullCancelRefs--
	scope := m.pullScopeToReleaseLocked(op)
	m.mu.Unlock()
	if scope != nil {
		scope.Release()
	}
}

func (m *Manager) pullScopeToReleaseLocked(op *operation) *stateScopeLease {
	if op == nil || op.kind != "pull" || !op.pullWorkerFinished || op.pullCancelRefs != 0 || op.pullScopeReleased {
		return nil
	}
	switch op.view.Status {
	case "succeeded", "failed", "cancelled", "interrupted":
		op.pullScopeReleased = true
		return op.stateScope
	default:
		// A failed worker with no terminal observation remains an owner, not
		// evidence that no later cancellation or recovery is required.
		return nil
	}
}

func stateDeliveryAdmissionError() error {
	return &Error{Cause: "state_delivery_busy", Message: "Local model updates are busy. Retry before starting a new operation."}
}

func (m *Manager) finishSetupStateUser(op *operation) {
	m.mu.Lock()
	op.stateUsers--
	m.mu.Unlock()
	m.maybeReleaseSetupLease(op)
}
