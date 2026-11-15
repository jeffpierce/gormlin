package onboardinglocal

import "errors"

var errSetupStageParentUnsupported = errors.New("setup staging parent is unsupported")

// setupStageHandle owns one exact live staging object. Failed cleanup keeps
// the handle and owner; it never authorizes reopening a saved path after boot.
type setupStageHandle interface {
	Cleanup() error
}
