//go:build !windows && !darwin && !linux

package hostprocess

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var errUnsupported = errors.New("host process observation is unavailable on this platform")

func Current(context.Context) (seam.HostProcessIdentity, error) {
	return seam.HostProcessIdentity{}, errUnsupported
}

func Observe(ctx context.Context, _ seam.HostProcessIdentity) seam.HostProcessObservation {
	reason := "unsupported_platform"
	if ctx != nil && ctx.Err() != nil {
		reason = "context_canceled"
	}
	return seam.HostProcessObservation{State: "unknown", Reason: reason, ObservedAt: time.Now().UTC()}
}
