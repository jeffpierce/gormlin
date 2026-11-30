//go:build !unix && !windows

package jobprocess

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func KillOrphan(ctx context.Context, id seam.HostProcessIdentity) (seam.OrphanOutcome, error) {
	if err := contextCause(ctx); err != nil {
		return seam.OrphanOutcome{}, err
	}
	observation := hostprocess.Observe(ctx, id)
	if observation.State == "dead" {
		return seam.OrphanOutcome{Ended: true, Cause: "group_absent"}, nil
	}
	return seam.OrphanOutcome{}, &OrphanError{Reason: "root_identity_" + identityReason(observation)}
}
