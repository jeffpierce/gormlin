package onboardinglocal

// setupStagePathOwner reserves a proposed pathname through the exact durable
// terminal observation for its resource. It never authorizes path cleanup.
// Fields are protected by Manager.mu.
type setupStagePathOwner struct {
	owner      *operation
	resourceID string
	creating   bool
}

func (m *Manager) bindSetupStageResource(stage *setupStagePathOwner, id string) {
	m.mu.Lock()
	stage.resourceID = id
	m.mu.Unlock()
}

// finishNewSetupStage releases the short create gate. If no filesystem entry
// was attempted, an unbound proposal can be discarded without guessing.
func (m *Manager) finishNewSetupStage(path string, lock *retainedPathLocker, stage *setupStagePathOwner, entered bool) {
	m.mu.Lock()
	stage.creating = false
	if !entered && lock.stage == stage {
		lock.stage = nil
	}
	if stage.owner != nil {
		m.releasePersistedStageOwnersLocked(stage.owner)
		m.changedOperation(stage.owner)
	}
	lock.active = false
	lock.activeOwner = nil
	lock.refs--
	if lock.refs == 0 && lock.stage == nil && m.retainedPaths[path] == nil && m.retainedPathLocks[path] == lock {
		delete(m.retainedPathLocks, path)
	}
	m.mu.Unlock()
}

// Caller holds m.mu after a successful status publication. A concurrent
// resource mutation forces a later snapshot before any token is released.
func (m *Manager) releasePersistedStageOwnersLocked(op *operation) {
	if op == nil || op.setupPersistError || op.setupResourceRevision != op.setupResourcePersisted {
		return
	}
	for _, resource := range op.setupResources {
		if resource.Path == "" || (resource.State != "released" && resource.State != "not_created") {
			continue
		}
		lock := m.retainedPathLocks[resource.Path]
		if lock == nil || lock.stage == nil || lock.stage.creating || lock.stage.owner != op || lock.stage.resourceID != resource.ID {
			continue
		}
		lock.stage = nil
		if lock.refs == 0 && m.retainedPaths[resource.Path] == nil && m.retainedPathLocks[resource.Path] == lock {
			delete(m.retainedPathLocks, resource.Path)
		}
	}
}

func (m *Manager) hasSetupStageOwnershipLocked(op *operation) bool {
	for _, lock := range m.retainedPathLocks {
		if (lock.stage != nil && lock.stage.owner == op) || (lock.active && lock.activeOwner == op) || (lock.cleanup != nil && lock.cleanup.owner == op) {
			return true
		}
	}
	return false
}

// The notification producer remains alive while a stage or path obligation
// may still publish a later exact-scope transition. Caller holds m.mu.
func (m *Manager) hasPendingSetupStageOwnershipLocked() bool {
	for _, lock := range m.retainedPathLocks {
		if lock.stage != nil || lock.cleanup != nil || lock.active {
			return true
		}
	}
	return false
}
