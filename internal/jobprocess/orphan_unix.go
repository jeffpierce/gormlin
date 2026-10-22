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
		return false, nil
	case "unknown":
		return false, &OrphanError{Reason: "root_identity_" + safeReason(observation.Reason)}
	case "alive":
	default:
		return false, &OrphanError{Reason: "root_identity_invalid_state"}
	}
	if err := contextCause(ctx); err != nil {
		return false, err
	}
	// Re-observe immediately before signaling. The process-group contract makes
	// PGID equal to the launched root PID; creation identity prevents acting on
	// a PID that has already been reused.
	observation = hostprocess.Observe(ctx, id)
	if observation.State == "dead" {
		return false, nil
	}
	if observation.State != "alive" {
		return false, &OrphanError{Reason: "root_identity_" + safeReason(observation.Reason)}
	}
	groupAlive, err := procgroup.Alive(int(id.PID))
	if err != nil {
		return false, &OrphanError{Reason: "group_observation_failed", Cause: err}
	}
	if !groupAlive {
		return false, nil
	}
	observation = hostprocess.Observe(ctx, id)
	if observation.State == "dead" {
		return false, nil
	}
	if observation.State != "alive" {
		return false, &OrphanError{Reason: "root_identity_" + safeReason(observation.Reason)}
	}
	if err := contextCause(ctx); err != nil {
		return false, err
	}
	if err := procgroup.Kill(int(id.PID)); err != nil {
		return false, &OrphanError{Reason: "group_kill_failed", Cause: err}
	}
	groupAlive, err = procgroup.Alive(int(id.PID))
	if err != nil {
		return true, &OrphanError{Reason: "group_reprobe_failed", Cause: err}
	}
	if groupAlive {
		return true, &OrphanError{Reason: "group_survived_kill", Cause: procgroup.ErrGroupSurvived}
	}
	return true, nil
}
