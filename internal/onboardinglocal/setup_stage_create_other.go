//go:build !windows

package onboardinglocal

import "os"

func createOwnedSetupStage(path string) (setupStageHandle, string, bool, error) {
	if err := os.Mkdir(path, 0700); err != nil {
		return nil, "", false, err
	}
	identity, err := setupStageIdentity(path)
	return nil, identity, true, err
}
