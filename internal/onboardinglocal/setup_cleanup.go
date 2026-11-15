package onboardinglocal

import "context"

// Failed, cancelled or panic-interrupted setup retires only the process this
// operation owns. A successful setup keeps its daemon for the host lifetime.
func (m *Manager) cleanupFailedSetup(op *operation) {
	m.mu.Lock()
	failed := op.view.Status == "failed" || op.view.Status == "cancelled" || op.setupWorkerPanicked
	process := op.process
	m.mu.Unlock()
	if !failed || process == nil {
		return
	}
	_, _, settled := m.settleProcess(op, process, true)
	if settled {
		m.retryRetainedPathsFor(context.Background(), op)
	}
}
