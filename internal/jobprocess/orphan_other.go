//go:build !unix && !windows

package jobprocess

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func KillOrphan(ctx context.Context, id seam.HostProcessIdentity) (bool, error) {
	if err := contextCause(ctx); err != nil {
		return false, err
	}
	observation := hostprocess.Observe(ctx, id)
	if observation.State == "dead" {
		return false, nil
	}
	return false, &OrphanError{Reason: "root_identity_" + safeReason(observation.Reason)}
}
