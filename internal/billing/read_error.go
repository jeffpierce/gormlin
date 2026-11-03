package billing

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadError identifies a local projection phase without exposing configuration,
// SQL parameters or provider bodies. The original cause remains unwrap-able.
type ReadError struct {
	Phase string
	Cause error
}

func (e *ReadError) Error() string            { return "billing read unavailable: " + e.Phase }
func (e *ReadError) BillingReadPhase() string { return e.Phase }
func (e *ReadError) Unwrap() error            { return e.Cause }

var errHostClosed = errors.New("billing host closed")

// shutdownRefusal returns the shutting_down refusal once the host's lifetime
// has ended (the window context is cancelled when shutdown begins) or the
// host is closed, carrying cause (the read's own failure, if any) so the log
// still says what happened. It returns nil while Gormlin is running.
func (h *Host) shutdownRefusal(cause error) error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	var lifetime error
	if h.ctx != nil {
		lifetime = h.ctx.Err()
	}
	if !closed && lifetime == nil {
		return nil
	}
	if cause == nil {
		cause = lifetime
	}
	if cause == nil {
		cause = errHostClosed
	}
	return &ReadError{Phase: seam.BillingReadPhaseShuttingDown, Cause: cause}
}
