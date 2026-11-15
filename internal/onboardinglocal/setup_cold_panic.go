package onboardinglocal

// A registered cold attempt owns its exact prepared write and lease. A panic
// cannot release them, leave it permanently busy, or skip a writer notice.
func (m *Manager) retainSetupColdOnPanic(cold *setupColdAttempt, scopeOwned *bool) {
	if p := recover(); p != nil {
		defer func() { panic(p) }()
		m.mu.Lock()
		retained := m.setupColdAttempts[cold.original.ID] == cold
		if retained && scopeOwned != nil {
			// Transfer before leave clears busy and permits another retry.
			*scopeOwned = false
		}
		m.mu.Unlock()
		defer m.leaveSetupColdAttempt(cold)
		_ = cold.attempt.notifyOnce()
	}
}
