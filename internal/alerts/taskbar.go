package alerts

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// errBadgeServiceAbsent: this desktop has no service that shows a badge. That
// is the desktop's normal state, not a failed update, so it is no warning.
var errBadgeServiceAbsent = errors.New("no badge service on this desktop")

// TaskbarBadgeSender owns the native taskbar overlay for the host window.
// Implementations serialize calls through the native apartment and retain no
// alert authority of their own.
type TaskbarBadgeSender interface {
	Available() bool
	Set(context.Context, seam.AlertBadgeObservation) error
	Close()
}
