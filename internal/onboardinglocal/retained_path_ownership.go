package onboardinglocal

import "errors"

// retainedPathCleanup is a single pre-admitted cleanup obligation. Its
// identity prevents an older completion from retiring a later registration.
// Every field is protected by Manager.mu.
type retainedPathCleanup struct {
	path    string
	owner   *operation
	cleanup func() error
	ready   bool
}

// tryRetainedPathOwner provides path-keyed exclusion without holding a mutex
// across filesystem, process, persistence, logging or notification callbacks.
func (m *Manager) tryRetainedPathOwner(path string, op *operation) *retainedPathLocker {
	m.mu.Lock()
	defer m.mu.Unlock()
	fencedOwner := op
	if fencedOwner == nil {
		fencedOwner = m.retainedPaths[path]
	}
	if fencedOwner != nil && fencedOwner.setupAggregateFence != nil {
		return nil
	}
	if m.retainedPathLocks == nil {
		m.retainedPathLocks = make(map[string]*retainedPathLocker)
	}
	lock := m.retainedPathLocks[path]
	if lock == nil {
		lock = &retainedPathLocker{}
		m.retainedPathLocks[path] = lock
	}
	if lock.active {
		return nil
	}
	if op == nil {
		op = m.retainedPaths[path]
	} else {
		if owner, exists := m.retainedPaths[path]; exists && owner != op {
			return nil
		}
		if lock.stage != nil && lock.stage.owner != op {
			return nil
		}
	}
	if op != nil && op.setupAggregateFence != nil {
		return nil
	}
	lock.active = true
	lock.activeOwner = op
	lock.refs++
	return lock
}

// A new stage must not reuse a pathname still retained by any earlier owner,
// even if the earlier physical directory has already disappeared.
func (m *Manager) tryNewSetupStageOwner(op *operation, path string) (*retainedPathLocker, *setupStagePathOwner) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if op != nil && op.setupAggregateFence != nil {
		return nil, nil
	}
	if _, exists := m.retainedPaths[path]; exists || m.setupStageHandles[path] != nil || m.pathCleanup[path] != nil {
		return nil, nil
	}
	if m.retainedPathLocks == nil {
		m.retainedPathLocks = make(map[string]*retainedPathLocker)
	}
	lock := m.retainedPathLocks[path]
	if lock == nil {
		lock = &retainedPathLocker{}
		m.retainedPathLocks[path] = lock
	}
	if lock.active || lock.refs != 0 || lock.cleanup != nil || lock.stage != nil {
		return nil, nil
	}
	lock.active = true
	lock.activeOwner = op
	lock.refs++
	stage := &setupStagePathOwner{owner: op, creating: true}
	lock.stage = stage
	return lock, stage
}

func (m *Manager) releaseRetainedPathOwner(path string, lock *retainedPathLocker) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if lock.activeOwner != nil {
		m.changedOperation(lock.activeOwner)
	}
	lock.active = false
	lock.activeOwner = nil
	lock.refs--
	if lock.refs == 0 && lock.stage == nil && m.retainedPaths[path] == nil && m.retainedPathLocks[path] == lock {
		delete(m.retainedPathLocks, path)
	}
}

// reserveRetainedPathCleanup must precede the external effect that may owe
// cleanup. An occupied path is refused before the caller performs that effect.
func (m *Manager) reserveRetainedPathCleanup(op *operation, path string, cleanup func() error) (*retainedPathCleanup, error) {
	if path == "" || cleanup == nil {
		return nil, errors.New("setup cleanup reservation is unavailable")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("setup host is stopping")
	}
	if op != nil && op.setupAggregateFence != nil {
		return nil, errors.New("setup cleanup is being confirmed")
	}
	if m.retainedPathLocks == nil {
		m.retainedPathLocks = make(map[string]*retainedPathLocker)
	}
	lock := m.retainedPathLocks[path]
	if lock == nil {
		lock = &retainedPathLocker{}
		m.retainedPathLocks[path] = lock
	}
	if owner, exists := m.retainedPaths[path]; (exists && owner != op) || lock.active || lock.cleanup != nil || m.pathCleanup[path] != nil ||
		(lock.stage != nil && (lock.stage.owner != op || lock.stage.creating)) {
		return nil, errors.New("setup cleanup path is already owned")
	}
	if m.retainedPaths == nil {
		m.retainedPaths = make(map[string]*operation)
	}
	token := &retainedPathCleanup{path: path, owner: op, cleanup: cleanup}
	lock.cleanup = token
	lock.refs++
	m.retainedPaths[path] = op
	m.bumpSetupProjection()
	return token, nil
}

// finishRetainedPathCleanup publishes the obligation only after the effect
// has returned or unwound. A proven non-attempt releases its reservation.
func (m *Manager) finishRetainedPathCleanup(token *retainedPathCleanup, attempted bool) error {
	if token == nil {
		return errors.New("setup cleanup reservation is unavailable")
	}
	m.mu.Lock()
	lock := m.retainedPathLocks[token.path]
	if lock == nil || lock.cleanup != token || token.ready {
		m.mu.Unlock()
		return errors.New("setup cleanup reservation changed")
	}
	if attempted {
		if m.pathCleanup == nil {
			m.pathCleanup = make(map[string]func() error)
		}
		token.ready = true
		m.pathCleanup[token.path] = token.cleanup
	} else {
		lock.cleanup = nil
		lock.refs--
	}
	if token.owner != nil {
		m.changedOperation(token.owner)
	}
	m.bumpSetupProjection()
	m.mu.Unlock()
	return nil
}
