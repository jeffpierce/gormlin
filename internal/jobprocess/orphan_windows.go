//go:build windows

package jobprocess

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// KillOrphan resolves the process group of a job whose host is gone.
//
// Every job process on Windows is created inside a job object that carries
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE (createJob in launch_windows.go). That
// object is unnamed and its handle is not inheritable, so the only handle to
// it is the one the launching host holds. When that host exits, the kernel
// closes that last handle and terminates every process still assigned to the
// job: the group cannot outlive the host that created it. A dead root is
// therefore a group that has ended, not one whose end cannot be observed.
//
// The root is observed as an exact incarnation (machine, pid and creation
// token), so a pid that another process has since reused is never mistaken
// for the recorded one. Nothing is killed here: a root that is still alive, or
// one whose identity cannot be established, is left for the caller to hold.
func KillOrphan(ctx context.Context, id seam.HostProcessIdentity) (seam.OrphanOutcome, error) {
	if err := contextCause(ctx); err != nil {
		return seam.OrphanOutcome{}, err
	}
	if !validProcessIdentity(id) {
		return seam.OrphanOutcome{}, &OrphanError{Reason: "identity_incomplete"}
	}
	observation := hostprocess.Observe(ctx, id)
	switch observation.State {
	case "dead":
		// The owner's job handle closed with kill-on-last-close: the tree is gone.
		return seam.OrphanOutcome{Ended: true, Cause: "group_ended_by_owner_job_close"}, nil
	case "alive":
		return seam.OrphanOutcome{}, &OrphanError{Reason: "root_alive_after_owner_exit"}
	default:
		return seam.OrphanOutcome{}, &OrphanError{Reason: "root_identity_" + identityReason(observation)}
	}
}
