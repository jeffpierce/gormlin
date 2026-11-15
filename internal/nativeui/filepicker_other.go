//go:build !windows && !darwin && !linux

package nativeui

// On a platform without a native picker built into this host, the capability is
// honestly absent: the caller gets one closed cause and can keep the known-
// location search usable instead of receiving a fabricated path or a silent
// fallback. No dialog, no filesystem read, no guess.

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Choose reports the typed unsupported result on this platform.
func Choose(ctx context.Context, owner uintptr, request Request) (Selection, error) {
	if !request.Purpose.Valid() {
		return Selection{}, pickError("purpose", seam.RefusalUnknownAction, ErrUnknownPurpose)
	}
	if err := contextCause(ctx); err != nil {
		return Selection{}, err
	}
	return Selection{}, pickError("open", seam.RefusalCapabilityNotWired, ErrUnsupported)
}
