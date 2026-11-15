package onboardinglocal

import "github.com/jeffpierce/gormlin/internal/seam"

// retainUnknownPanickedLaunch never infers whether Start created a child. The
// original reservation remains reachable for shutdown and prevents another
// launch from treating the missing return as proof that nothing happened.
func (m *Manager) retainUnknownPanickedLaunch(reservation *ownedLaunch) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.launches[reservation]; !ok {
		return
	}
	reservation.unknown = true
	m.markPanickedLaunchUnconfirmedLocked(reservation)
}

// retainPanickedLaunchHandle transfers the exact returned handle to the
// existing cleanup owner before the launcher panic is propagated. No process
// identifier is reconstructed from a path, PID, or failed identity call.
func (m *Manager) retainPanickedLaunchHandle(reservation *ownedLaunch, resourceID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.launches[reservation]; !ok {
		return
	}
	process, op := reservation.process, reservation.op
	reservation.unknown = true
	m.markPanickedLaunchUnconfirmedLocked(reservation)
	if process == nil {
		return
	}
	if m.ownedProcesses == nil {
		m.ownedProcesses = make(map[seam.JobProcess]struct{})
	}
	if m.processOperations == nil {
		m.processOperations = make(map[seam.JobProcess]*operation)
	}
	m.ownedProcesses[process] = struct{}{}
	m.processOperations[process] = op
	if op != nil {
		if op.process == nil {
			op.process = process
		}
		if resourceID != "" {
			if op.processResources == nil {
				op.processResources = make(map[seam.JobProcess]string)
			}
			op.processResources[process] = resourceID
			for i := range op.setupResources {
				if op.setupResources[i].ID == resourceID {
					op.setupResources[i].State = "unconfirmed"
					op.setupResourceRevision++
					break
				}
			}
		}
	}
	task, err := m.beginProcessCleanupLocked(op, process, true)
	if err != nil || task == nil {
		// The reservation itself still owns the exact handle. Close will
		// report that its launch outcome and cleanup remain unconfirmed.
		return
	}
	reservation.task = task
	delete(m.launches, reservation)
	close(reservation.done)
	m.bumpSetupProjection()
}

// No callback is invoked while m.mu is held.
func (m *Manager) markPanickedLaunchUnconfirmedLocked(reservation *ownedLaunch) {
	if op := reservation.op; op != nil && op.view.Cause != "process_cleanup_unconfirmed" {
		op.cleanupPreviousCause = op.view.Cause
		op.view.Cause, op.view.ObservedAt = "process_cleanup_unconfirmed", now()
	}
	m.bumpSetupProjection()
}
