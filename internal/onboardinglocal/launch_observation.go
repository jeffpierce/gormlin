package onboardinglocal

import "context"

// Called only with m.mu held. Unreturned or contract-violating launcher
// outcomes are not treated as proof that no process exists.
func (m *Manager) markLaunchUnconfirmedLocked(launch *ownedLaunch) bool {
	op := launch.op
	if op != nil && op.view.Cause != "process_cleanup_unconfirmed" {
		op.cleanupPreviousCause = op.view.Cause
		op.view.Cause, op.view.ObservedAt = "process_cleanup_unconfirmed", now()
		m.bumpSetupProjection()
		return true
	}
	return false
}

func (m *Manager) hasLaunchForLocked(op *operation) bool {
	for launch := range m.launches {
		if launch.op == op {
			return true
		}
	}
	return false
}

func (m *Manager) restoreLaunchCauseLocked(op *operation) bool {
	if op == nil || op.view.Cause != "process_cleanup_unconfirmed" || m.hasLaunchForLocked(op) {
		return false
	}
	for process := range m.pendingProcesses {
		if m.processOperations[process] == op {
			return false
		}
	}
	cause := op.cleanupPreviousCause
	if op.cancelRequested {
		cause = "cancel_requested"
		if m.ctx.Err() != nil {
			cause = "host_shutdown"
		}
	}
	op.view.Cause, op.view.ObservedAt = cause, now()
	m.bumpSetupProjection()
	return true
}

func (m *Manager) waitOwnedLaunches(ctx context.Context) int {
	m.mu.Lock()
	launches := make([]*ownedLaunch, 0, len(m.launches))
	for launch := range m.launches {
		if m.markLaunchUnconfirmedLocked(launch) {
			m.changedOperation(launch.op)
		}
		launches = append(launches, launch)
	}
	m.mu.Unlock()
	unknown := 0
	for _, launch := range launches {
		select {
		case <-launch.done:
			if launch.task != nil {
				_, _, settled := m.waitProcessCleanup(ctx, launch.task, launch.op)
				if !settled {
					unknown++
				}
			}
		case <-ctx.Done():
			select {
			case <-launch.done:
				if launch.task != nil {
					select {
					case <-launch.task.done:
						if !launch.task.settled {
							unknown++
						}
					default:
						unknown++
					}
				}
			default:
				unknown++
			}
		}
	}
	return unknown
}
