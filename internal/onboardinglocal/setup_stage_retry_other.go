//go:build !windows

package onboardinglocal

func (m *Manager) qualifyOwnedSetupStageRetry(*operation, string) (bool, error) {
	return false, nil
}
