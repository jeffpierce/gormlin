package onboardinglocal

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const ownedCleanupWait = 1500 * time.Millisecond

func (m *Manager) Close() {
	delivery := m.ensureStateDelivery()
	delivery.BeginClose()
	m.mu.Lock()
	firstClose := !m.closed
	m.closed = true
	m.bumpSetupProjection()
	if firstClose {
		for _, op := range m.ops {
			if op.view.Status == "queued" || op.view.Status == "running" {
				op.cancelRequested = true
				op.cancel()
			}
		}
	}
	m.mu.Unlock()
	if firstClose {
		m.stop()
	}
	if m.requestSetupShutdownHandoffs() {
		m.log.Warn("onboarding setup shutdown handoff remains pending", "module", "onboarding.local", "cause_type", "setup_release_pending", "resource_retained", true)
	}
	if m.trySetupPinRelease() {
		m.log.Warn("onboarding setup pin release remains pending", "module", "onboarding.local", "cause_type", "setup_release_pending", "resource_retained", true)
	}
	ctx, cancel := context.WithTimeout(context.Background(), ownedCleanupWait)
	defer cancel()
	if errs := m.settleAllOwnedProcesses(ctx); len(errs) != 0 {
		m.log.Warn("onboarding local cleanup remains unconfirmed", "module", "onboarding.local",
			"cause_type", "process_cleanup_unconfirmed", "retained_processes", len(errs))
	}
	if unknown := m.waitOwnedLaunches(ctx); unknown != 0 {
		m.log.Warn("onboarding process launch outcome remains unconfirmed", "module", "onboarding.local",
			"cause_type", "process_cleanup_unconfirmed", "retained_launches", unknown)
	}
	if !m.waitForOwnedWork(ctx) {
		m.log.Warn("onboarding local shutdown join remains unconfirmed", "module", "onboarding.local",
			"cause_type", "operation_join_unconfirmed", "resource_retained", true)
	}
	if ctx.Err() == nil {
		if retained := m.retryRetainedPaths(ctx); retained != 0 {
			m.log.Warn("onboarding retained paths remain unresolved", "module", "onboarding.local",
				"cause_type", "staging_cleanup_unconfirmed", "retained_paths", retained)
		}
	}
	m.tryFinishStateProducers()
	if !delivery.CloseWithin(ctx) {
		m.mu.Lock()
		blocker := m.stateProducerBlockerLocked()
		m.mu.Unlock()
		m.log.Warn("onboarding state delivery remains unconfirmed", "module", "onboarding.local", "cause_type", "state_delivery_unconfirmed", "resource_retained", true, "still_owned", blocker)
	}
}

// waitForOwnedWork starts exactly one waiter after closed prevents all future
// WaitGroup additions. A timeout leaves that same waiter reachable for a later
// Close, rather than spawning another detached goroutine.
func (m *Manager) waitForOwnedWork(ctx context.Context) bool {
	m.mu.Lock()
	if !m.wgWaitStarted {
		m.wgWaitStarted = true
		done := m.wgDone
		go func() {
			m.wg.Wait()
			close(done)
			m.tryFinishStateProducers()
		}()
	}
	done := m.wgDone
	m.mu.Unlock()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// beginOwnedWork admits synchronous owner cleanup before Close's join barrier.
func (m *Manager) beginOwnedWork() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false
	}
	m.wg.Add(1)
	return true
}

func (m *Manager) ownProcess(op *operation, process seam.JobProcess) {
	if process == nil {
		return
	}
	m.mu.Lock()
	m.ownedProcesses[process] = struct{}{}
	m.processOperations[process] = op
	m.bumpSetupProjection()
	if op != nil {
		op.process = process
	}
	m.mu.Unlock()
}

// settleProcess retains and observes one cleanup attempt with a bounded wait.
func (m *Manager) settleProcess(op *operation, process seam.JobProcess, terminate bool) (seam.JobProcessExit, error, bool) {
	return m.settleProcessContext(context.Background(), op, process, terminate)
}

type pendingOwnedCleanup struct {
	op   *operation
	task *ownedCleanupAttempt
}

func (m *Manager) ownedCleanupSnapshot() ([]pendingOwnedCleanup, []error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var tasks []pendingOwnedCleanup
	var errs []error
	for process := range m.ownedProcesses {
		op := m.processOperations[process]
		task, err := m.beginProcessCleanupLocked(op, process, true)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		tasks = append(tasks, pendingOwnedCleanup{op: op, task: task})
	}
	return tasks, errs
}

func (m *Manager) settleAllOwnedProcesses(ctx context.Context) []error {
	tasks, errs := m.ownedCleanupSnapshot()
	for _, item := range tasks {
		_, err, settled := m.waitProcessCleanup(ctx, item.task, item.op)
		if !settled {
			errs = append(errs, err)
		}
	}
	return errs
}
