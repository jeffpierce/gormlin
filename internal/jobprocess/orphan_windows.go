//go:build windows

package jobprocess

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// KillOrphan observes the exact stored process incarnation. Windows job
// objects kill the contained tree when the former owner closes its last handle;
// a still-live root has no safe durable tree handle in a replacement host.
func KillOrphan(ctx context.Context, id seam.HostProcessIdentity) (bool, error) {
	if err := contextCause(ctx); err != nil {
		return false, err
	}
	if !validProcessIdentity(id) {
		return false, &OrphanError{Reason: "identity_incomplete"}
	}
	observation := hostprocess.Observe(ctx, id)
	switch observation.State {
	case "dead":
		// Kill-on-last-close requests whole-job termination, but the unnamed
		// handle is gone. A dead root alone cannot observe surviving descendants.
		return false, &OrphanError{Reason: "group_end_unobservable_after_owner_exit"}
	case "alive":
		return false, &OrphanError{Reason: "root_alive_after_owner_exit"}
	default:
		return false, &OrphanError{Reason: "root_identity_" + identityReason(observation)}
	}
}
