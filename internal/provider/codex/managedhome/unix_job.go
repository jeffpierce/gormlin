//go:build unix

package managedhome

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/procgroup"
)

const v2OwnerContract = "posix-process-group-v1"

func leasePGID(marker leaseMarker) int { return marker.PID }

func currentSessionID(ctx context.Context) (uint32, error) {
	if ctx != nil && ctx.Err() != nil {
		return 0, ctx.Err()
	}
	return 0, nil
}

func probeLeaseJob(marker leaseMarker) (jobState, error) {
	if marker.PID == 0 {
		return jobAbsent, nil
	}
	alive, err := procgroup.Alive(marker.PID)
	if err != nil {
		return jobUnknown, err
	}
	if !alive {
		return jobEmpty, nil
	}
	creation, present, err := hostprocess.CreationToken(marker.PID)
	if err != nil {
		return jobUnknown, err
	}
	if present && creation != marker.CreationToken {
		// The old group has disappeared and this PGID belongs to another child.
		return jobEmpty, nil
	}
	return jobActive, nil // The exact leader or its remaining group members.
}

func terminateOrphanJob(ctx context.Context, marker leaseMarker) error {
	state, err := probeLeaseJob(marker)
	if err != nil || state != jobActive {
		return err
	}
	return procgroup.Terminate(ctx, marker.PID, 5*time.Second)
}
