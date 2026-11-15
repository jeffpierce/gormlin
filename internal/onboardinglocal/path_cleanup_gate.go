package onboardinglocal

import "errors"

// beginPathCleanup reserves the interval in which a retained path is detached
// or removed. Launch admission uses the same lock, so a new ordinary launch
// cannot start between the ownership check and the filesystem operation.
func (m *Manager) beginPathCleanup(op *operation, path string) (*ownedLaunch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if op != nil && op.setupAggregateFence != nil {
		return nil, errors.New("setup cleanup is being confirmed")
	}
	if m.retainedPaths == nil {
		m.retainedPaths = make(map[string]*operation)
	}
	if owner, exists := m.retainedPaths[path]; exists && owner != op {
		return nil, errors.New("staging path belongs to a different owner")
	}
	if lock := m.retainedPathLocks[path]; lock != nil && lock.stage != nil && lock.stage.owner != op {
		return nil, errors.New("staging path belongs to a different stage owner")
	}
	if op != nil && op.cleanupProducers != 0 {
		m.retainedPaths[path] = op
		m.bumpSetupProjection()
		return nil, errors.New("staging path retained while process cleanup is being confirmed")
	}
	for process := range m.ownedProcesses {
		if m.processOperations[process] == op {
			m.retainedPaths[path] = op
			m.bumpSetupProjection()
			return nil, errors.New("staging path retained while an owned process remains")
		}
	}
	if m.hasLaunchForLocked(op) {
		m.retainedPaths[path] = op
		m.bumpSetupProjection()
		return nil, errors.New("staging path retained while a process launch is unconfirmed")
	}
	if m.launches == nil {
		m.launches = make(map[*ownedLaunch]struct{})
	}
	gate := &ownedLaunch{op: op, done: make(chan struct{}), cleanupGate: true, cleanupPath: path}
	m.launches[gate] = struct{}{}
	m.bumpSetupProjection()
	return gate, nil
}

func (m *Manager) endPathCleanup(gate *ownedLaunch) {
	m.mu.Lock()
	delete(m.launches, gate)
	m.bumpSetupProjection()
	close(gate.done)
	// The caller still owns the logical path reservation. It sends the
	// coalesced state notification after releasing that ownership.
	m.restoreLaunchCauseLocked(gate.op)
	m.mu.Unlock()
}

// pathCleanupHasOwnersLocked ignores only the reservation held by this path;
// any other launch or process can still be using the retained resource.
func (m *Manager) pathCleanupHasOwnersLocked(op *operation, gate *ownedLaunch) bool {
	if op != nil && op.cleanupProducers != 0 {
		return true
	}
	for process := range m.ownedProcesses {
		if m.processOperations[process] == op {
			return true
		}
	}
	for launch := range m.launches {
		if launch != gate && launch.op == op {
			return true
		}
	}
	return false
}
