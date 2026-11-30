//go:build unix

package jobprocess

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/procgroup"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// KillOrphan only targets the process group created with root PID as its PGID.
// A missing or reused root PID is never used as authority to signal a group.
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
		return observeUnownedGroup(id)
	case "alive":
	default:
		return seam.OrphanOutcome{}, &OrphanError{Reason: "root_identity_" + identityReason(observation)}
	}
	if err := contextCause(ctx); err != nil {
		return seam.OrphanOutcome{}, err
	}
	// Re-observe immediately before signaling. The process-group contract makes
	// PGID equal to the launched root PID; creation identity prevents acting on
	// a PID that has already been reused.
	observation = hostprocess.Observe(ctx, id)
	if observation.State == "dead" {
		return observeUnownedGroup(id)
	}
	if observation.State != "alive" {
		return seam.OrphanOutcome{}, &OrphanError{Reason: "root_identity_" + identityReason(observation)}
	}
	groupAlive, err := procgroup.Alive(int(id.PID))
	if err != nil {
		return seam.OrphanOutcome{}, &OrphanError{Reason: "group_observation_failed", Cause: err}
	}
	if !groupAlive {
		return seam.OrphanOutcome{Ended: true, Cause: "group_absent"}, nil
	}
	observation = hostprocess.Observe(ctx, id)
	if observation.State == "dead" {
		return observeUnownedGroup(id)
	}
	if observation.State != "alive" {
		return seam.OrphanOutcome{}, &OrphanError{Reason: "root_identity_" + identityReason(observation)}
	}
	if err := contextCause(ctx); err != nil {
		return seam.OrphanOutcome{}, err
	}
	if err := procgroup.Kill(int(id.PID)); err != nil {
		return seam.OrphanOutcome{}, &OrphanError{Reason: "group_kill_failed", Cause: err}
	}
	groupAlive, err = procgroup.Alive(int(id.PID))
	if err != nil {
		return seam.OrphanOutcome{Killed: true}, &OrphanError{Reason: "group_reprobe_failed", Cause: err}
	}
	if groupAlive {
		return seam.OrphanOutcome{Killed: true}, &OrphanError{Reason: "group_survived_kill", Cause: procgroup.ErrGroupSurvived}
	}
	return seam.OrphanOutcome{Killed: true, Ended: true, Cause: "group_killed"}, nil
}

// A dead or reused root does not establish that descendants are gone. Probe
// only: a surviving/reused PGID cannot safely be signaled without its root's
// exact identity. Absence, unlike a successful kill request, proves emptiness.
func observeUnownedGroup(id seam.HostProcessIdentity) (seam.OrphanOutcome, error) {
	alive, err := procgroup.Alive(int(id.PID))
	if err != nil {
		return seam.OrphanOutcome{}, &OrphanError{Reason: "group_observation_failed", Cause: err}
	}
	if alive {
		return seam.OrphanOutcome{}, &OrphanError{Reason: "root_dead_group_identity_unqualified"}
	}
	return seam.OrphanOutcome{Ended: true, Cause: "group_absent"}, nil
}
