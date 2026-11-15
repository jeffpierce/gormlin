package jobcontrol

import (
	"context"
	"runtime"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.OperatorJobResourceResolver = (*Authority)(nil)

// This is an operator disposition of legacy Windows records, not cancellation
// or proof of process-group exit. Do not extend it to future named groups.
func (a *Authority) resourceResolutionReason(job seam.JobRecord, actor seam.JobControlActor, observation *seam.HostProcessObservation) string {
	if job.State != seam.JobTerminal {
		if job.ExternalOutcomeUnconfirmed {
			return "external_effect_completion_unconfirmed"
		}
		if owned := a.lookup(job.JobTarget); owned != nil && owned.externalUnconfirmed.Load() {
			return "external_effect_completion_unconfirmed"
		}
		if seam.JobUsesContainer(job) {
			if observation != nil && observation.State == "dead" && seam.JobExternalOutcomeUnresolved(job) {
				return "external_effect_completion_unconfirmed"
			}
			return "container_not_legacy_windows_group"
		}
	}
	if runtime.GOOS != "windows" {
		return "legacy_windows_only"
	}
	if a.closing.Load() {
		return "owner_shutting_down"
	}
	if _, ok := a.Store.(seam.JobLegacyResourceResolver); !ok {
		return "resource_resolution_unavailable"
	}
	if actor.Endpoint.PrincipalID == "" || actor.Endpoint.HostID == "" || actor.Endpoint.PrincipalID != job.Producer.PrincipalID ||
		a.Owner.MachineID == "" || job.Owner.MachineID != a.Owner.MachineID {
		return "resource_resolution_scope_mismatch"
	}
	if job.State == seam.JobTerminal || seam.JobResourcesRetained(job) {
		return "job_already_resolved"
	}
	if a.lookup(job.JobTarget) != nil {
		return "process_owned_by_current_host"
	}
	if job.Owner.PID == 0 || job.Owner.CreationToken == "" || job.Process == nil || job.Process.PID == 0 ||
		job.Process.CreationToken == "" || job.Process.MachineID != job.Owner.MachineID {
		return "legacy_process_identity_incomplete"
	}
	if job.Exit != nil && job.Exit.RootExited && job.Exit.GroupEmpty {
		return "group_end_already_observed"
	}
	if observation == nil || observation.State != "dead" || observation.ObservedAt.IsZero() {
		return "owner_not_confirmed_dead"
	}
	return ""
}

func (a *Authority) ResolveResources(ctx context.Context, command seam.JobResolveResourcesCommand) (seam.JobAdmission, error) {
	actor, err := a.QualifyJobActor(ctx, command.Actor)
	if err != nil {
		return seam.JobAdmission{}, err
	}
	command.Actor = actor
	// Serialize with boot recovery. Shutdown cannot pass the admission barrier
	// while this bounded output/file operation is being committed.
	a.recoverMu.Lock()
	a.admitMu.RLock()
	job, err := a.resolveResourcesLocked(ctx, command)
	a.admitMu.RUnlock()
	a.recoverMu.Unlock()
	if err != nil {
		return seam.JobAdmission{}, err
	}
	a.finishActions(job)
	a.observeTerminal(job, false)
	a.Logger.Warn("legacy job resolved with resources retained", "job_id", job.JobID,
		"job_attempt_id", job.JobAttemptID, "actor_host_id", actor.Endpoint.HostID,
		"owner_pid", job.Owner.PID, "owner_creation_token", job.Owner.CreationToken,
		"capacity_released", true, "processes_stopped", false, "resources_deleted", false,
		"cause", "legacy_windows_group_unobservable", "effect", seam.JobRetainedResourcesWarning)
	return seam.JobAdmission{Job: job}, nil
}

func (a *Authority) resolveResourcesLocked(ctx context.Context, command seam.JobResolveResourcesCommand) (seam.JobRecord, error) {
	if err := ctx.Err(); err != nil {
		return seam.JobRecord{}, err
	}
	job, err := a.Store.Get(ctx, command.JobTarget)
	if err != nil {
		return seam.JobRecord{}, err
	}
	var observation *seam.HostProcessObservation
	if a.Observe != nil {
		value := a.Observe(ctx, job.Owner)
		observation = &value
	}
	if reason := a.resourceResolutionReason(job, command.Actor, observation); reason != "" {
		return seam.JobRecord{}, problem(seam.CodeJobDenied, "resource resolution refused: "+reason)
	}
	if command.ExpectedRevision != job.ControlRevision {
		return seam.JobRecord{}, problem(seam.CodeJobStale, "job changed; inspect it before resolving resources")
	}
	if _, err = a.OutputStore.Inspect(ctx, job.JobTarget); err == nil {
		if _, err = a.OutputStore.Abandon(ctx, job.JobTarget); err != nil {
			return seam.JobRecord{}, err
		}
	} else if errorCode(err) != seam.CodeJobMissing {
		return seam.JobRecord{}, err
	}
	if err := ctx.Err(); err != nil {
		return seam.JobRecord{}, err
	}
	return a.Store.(seam.JobLegacyResourceResolver).ResolveLegacyResources(ctx, command, job.Owner, *observation)
}
