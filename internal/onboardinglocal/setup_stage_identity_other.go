//go:build !unix && !windows

package onboardinglocal

import "errors"

func setupStageIdentity(string) (string, error) {
	return "", errors.New("setup staging directory identity unsupported")
}
