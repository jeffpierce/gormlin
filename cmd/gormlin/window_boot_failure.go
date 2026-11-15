package main

import (
	"fmt"
	"log/slog"
)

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

// Record the original failure before cleanup can wait indefinitely for positive
// native retirement. An error return alone cannot reach boot's logger then.
func recordWindowStartupFailure(log *slog.Logger, stage string, err error) {
	log.Error("window startup failed", "module", "cli", "receipt", true,
		"stage", stage, "cause_type", fmt.Sprintf("%T", err), "cause", err.Error(),
		"effect", "startup_failed_cleanup_pending")
}
