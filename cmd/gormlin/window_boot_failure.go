package main

import "fmt"

// Only the window lifecycle owner knows whether the app document could render.
// Boot uses this evidence to select a native alert for creation failures.
type windowPreSurfaceError struct {
	stage string
	err   error
}

func (e *windowPreSurfaceError) Error() string { return fmt.Sprintf("window %s: %v", e.stage, e.err) }
func (e *windowPreSurfaceError) Unwrap() error { return e.err }
func preSurfaceFailure(stage string, err error) error {
	return &windowPreSurfaceError{stage: stage, err: err}
}
