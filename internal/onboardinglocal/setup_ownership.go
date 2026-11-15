package onboardinglocal

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// conflictingSetupLocked returns an existing setup that owns the same endpoint
// or the same local installation target. The caller must hold m.mu.
func (m *Manager) conflictingSetupLocked(endpoint string, local bool) *operation {
	conflicts := func(op *operation) bool {
		return op != nil && op.kind == "embedding_setup" &&
			(op.endpoint == endpoint || (local && op.stage == "install_download"))
	}
	for _, op := range m.ops {
		if conflicts(op) && (op.view.Status == "queued" || op.view.Status == "running") {
			return op
		}
	}
	for process := range m.pendingProcesses {
		if conflicts(m.processOperations[process]) {
			return m.processOperations[process]
		}
	}
	for launch := range m.launches {
		if conflicts(launch.op) {
			return launch.op
		}
	}
	for path, op := range m.retainedPaths {
		if op != nil && op.kind == "embedding_setup" &&
			(op.endpoint == endpoint || (local && op.stage == "install_download" && m.pathCleanup[path] != nil)) {
			return op
		}
	}
	return nil
}

// retryConflictingSetupResources retries only owners that block this endpoint
// or its local install target. It registers the synchronous retry with Close.
func (m *Manager) retryConflictingSetupResources(ctx context.Context, endpoint string, local bool) bool {
	if !m.beginOwnedWork() {
		return false
	}
	defer m.wg.Done()
	m.mu.Lock()
	var process seam.JobProcess
	var owner *operation
	for candidate := range m.pendingProcesses {
		candidateOwner := m.processOperations[candidate]
		if candidateOwner != nil && candidateOwner.kind == "embedding_setup" &&
			(candidateOwner.endpoint == endpoint || (local && candidateOwner.stage == "install_download")) {
			process, owner = candidate, candidateOwner
			break
		}
	}
	paths := make([]string, 0, len(m.retainedPaths))
	for path, candidateOwner := range m.retainedPaths {
		if candidateOwner != nil && candidateOwner.kind == "embedding_setup" &&
			(candidateOwner.endpoint == endpoint || (local && candidateOwner.stage == "install_download" && m.pathCleanup[path] != nil)) {
			paths = append(paths, path)
		}
	}
	m.mu.Unlock()
	if process != nil {
		_, _, _ = m.settleProcessContext(ctx, owner, process, true)
	}
	m.waitRetainedPaths(ctx, paths)
	return ctx.Err() == nil
}
