package jobcontrol

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func checkActor(actor seam.JobControlActor) error {
	if actor.Endpoint.PrincipalID == "" || actor.Endpoint.HostID == "" || actor.Endpoint.EndpointID == "" || actor.Endpoint.Generation <= 0 {
		return problem(seam.CodeJobDenied, "host-stamped job actor is required")
	}
	return nil
}

func (a *Authority) visible(ctx context.Context, actor seam.JobControlActor, target seam.JobTarget) (seam.JobRecord, error) {
	if err := checkActor(actor); err != nil {
		return seam.JobRecord{}, err
	}
	job, err := a.Store.Get(ctx, target)
	if err != nil {
		return seam.JobRecord{}, err
	}
	if job.Producer.PrincipalID != actor.Endpoint.PrincipalID || job.Owner.MachineID != a.Owner.MachineID {
		return seam.JobRecord{}, problem(seam.CodeJobDenied, "job belongs to a different principal or owner machine")
	}
	return job, nil
}

func (a *Authority) List(ctx context.Context, actor seam.JobControlActor, query seam.JobListQuery) (seam.JobList, error) {
	actor, err := a.QualifyJobActor(ctx, actor)
	if err != nil {
		return seam.JobList{}, err
	}
	if err := checkActor(actor); err != nil {
		return seam.JobList{}, err
	}
	// Surface host IDs identify a launch, not the machine. Retained jobs from
	// an earlier launch remain readable without changing their producer identity.
	query.PrincipalID, query.HostID, query.OwnerMachineID = actor.Endpoint.PrincipalID, "", a.Owner.MachineID
	page, err := a.Store.List(ctx, query)
	if err == nil {
		a.Logger.Debug("job list observed", "principal_id", query.PrincipalID,
			"actor_host_id", actor.Endpoint.HostID, "owner_machine_id", query.OwnerMachineID,
			"read_scope", "principal_owner_machine", "job_count", len(page.Jobs), "has_more", page.NextCursor != "")
	}
	return page, err
}

func (a *Authority) Status(ctx context.Context, actor seam.JobControlActor, target seam.JobTarget) (seam.JobStatus, error) {
	actor, err := a.QualifyJobActor(ctx, actor)
	if err != nil {
		return seam.JobStatus{}, err
	}
	job, err := a.visible(ctx, actor, target)
	if err != nil {
		return seam.JobStatus{}, err
	}
	status := seam.JobStatus{Job: job, OutputUnavailable: true, Actions: []seam.JobAction{}}
	if reader, ok := a.Store.(interface {
		ReadForeground(context.Context, seam.JobTarget) (*seam.JobWaiter, *seam.JobResultOutboxRecord, error)
	}); ok {
		status.Waiter, status.ResultDelivery, err = reader.ReadForeground(ctx, target)
		if err != nil {
			return seam.JobStatus{}, err
		}
	}
	status.Actions, err = a.Store.Actions(ctx, target)
	if err != nil {
		return seam.JobStatus{}, err
	}
	if coverage, outputErr := a.OutputStore.Inspect(ctx, target); outputErr == nil {
		status.Output, status.OutputUnavailable = &coverage, false
	} else if errorCode(outputErr) != seam.CodeJobMissing || job.Process != nil {
		return seam.JobStatus{}, outputErr
	}
	status.CanCancel = job.State != seam.JobTerminal && !a.closing.Load() &&
		job.Producer.HostID == actor.Endpoint.HostID && a.lookup(target) != nil
	if job.State != seam.JobTerminal && a.Observe != nil && a.lookup(target) == nil {
		observation := a.Observe(ctx, job.Owner)
		status.OwnerObservation = &observation
	}
	return status, nil
}

func (a *Authority) Output(ctx context.Context, actor seam.JobControlActor, query seam.JobOutputQuery) (seam.JobOutputPage, error) {
	actor, err := a.QualifyJobActor(ctx, actor)
	if err != nil {
		return seam.JobOutputPage{}, err
	}
	if _, err := a.visible(ctx, actor, query.JobTarget); err != nil {
		return seam.JobOutputPage{}, err
	}
	return a.OutputStore.Read(ctx, query)
}
