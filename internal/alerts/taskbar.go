package alerts

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TaskbarBadgeSender owns the native taskbar overlay for the host window.
// Implementations serialize calls through the native apartment and retain no
// alert authority of their own.
type TaskbarBadgeSender interface {
	Available() bool
	Set(context.Context, seam.AlertBadgeObservation) error
	Close()
}
