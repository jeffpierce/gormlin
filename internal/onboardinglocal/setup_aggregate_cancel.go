package onboardinglocal

import "context"

// continuePendingSetupCancel runs only after the exact aggregate status has
// been confirmed and its guard released. A pending response never claims that
// this request was durably accepted; its owner remains retained until saved.
func (m *Manager) continuePendingSetupCancel(op *operation) {
	m.mu.Lock()
	if op == nil || op.setupCancelPending != 1 || op.setupAggregateFence != nil || op.setupLease == nil || op.setupLease.releasing || op.setupLease.handedOff || m.ops[op.setupJobID] != op {
		m.mu.Unlock()
		return
	}
	op.setupCancelPending = 2
	op.stateUsers++
	op.cancelRequested = true
	op.view.Cause = "persistence_unconfirmed"
	op.view.ObservedAt = now()
	op.setupPersistError = true
	m.bumpSetupProjection()
	m.mu.Unlock()
	defer m.finishSetupStateUser(op)
	m.changedOperation(op)
	if err := m.persistSetupExpected(context.Background(), op, "", false); err != nil {
		m.log.Warn("onboarding setup cancellation remains unconfirmed", "module", "onboarding.local", "operation_id", op.id, "cause_type", "persistence_unconfirmed")
	}
}
