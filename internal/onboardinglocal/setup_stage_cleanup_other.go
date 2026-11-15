//go:build !windows

package onboardinglocal

func cleanupOwnedSetupStage(*Manager, *operation, string) (bool, error) { return false, nil }
