//go:build !darwin && !windows && !linux

package onboardinglocal

import "context"

type unsupportedInstaller struct{}

func newPlatformInstaller() platformInstaller { return unsupportedInstaller{} }
func (unsupportedInstaller) observe(context.Context, *Manager, *operation) installObservation {
	return installObservation{platform: "unsupported", state: "unsupported", cause: "unsupported_platform"}
}
func (unsupportedInstaller) install(context.Context, *Manager, *operation) error {
	return &Error{Cause: "unsupported_platform"}
}
func (unsupportedInstaller) start(context.Context, *Manager, *operation, string) error {
	return &Error{Cause: "unsupported_platform"}
}
