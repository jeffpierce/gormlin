//go:build windows

package onboardinglocal

import "errors"

func cleanupOwnedSetupStage(m *Manager, op *operation, path string) (bool, error) {
	if op == nil || op.kind != "embedding_setup" {
		return false, nil
	}
	m.mu.Lock()
	handle := m.setupStageHandles[path]
	m.mu.Unlock()
	if handle == nil {
		return true, errors.New("exact setup staging handle is unavailable")
	}
	if err := handle.Cleanup(); err != nil {
		return true, err
	}
	m.mu.Lock()
	if m.setupStageHandles[path] != handle {
		m.mu.Unlock()
		return true, errors.New("setup staging owner changed")
	}
	delete(m.setupStageHandles, path)
	m.bumpSetupProjection()
	m.mu.Unlock()
	return true, nil
}
