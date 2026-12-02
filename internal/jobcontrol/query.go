package jobcontrol

import (
	"context"
	"path"
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) List(ctx context.Context, actor seam.JobControlActor, query seam.JobListQuery) (seam.JobList, error) {
	actor, err := a.QualifyJobActor(ctx, actor)
	if err != nil {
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
	target, err = a.resolveCurrentAttempt(ctx, actor, target)
	if err != nil {
		return seam.JobStatus{}, err
	}
	job, err := a.Store.Get(ctx, target)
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
	if actor.Endpoint.PrincipalID == "" || actor.Endpoint.PrincipalID != job.Producer.PrincipalID || a.Owner.MachineID == "" || a.Owner.MachineID != job.Owner.MachineID {
		status.ActionsError = "Command action history is outside the selected principal and machine."
	} else if reader, ok := a.Store.(seam.JobActionPageRepository); ok {
		page, readErr := reader.ActionPage(ctx, target, "", 50)
		if readErr != nil {
			status.ActionsError, _ = diag.RedactText(readErr.Error())
			a.Logger.Warn("job action history unavailable", "job_id", target.JobID, "job_attempt_id", target.JobAttemptID, "cause", status.ActionsError)
		} else {
			status.Actions, status.ActionsNextCursor, status.ActionsIncompleteReason = page.Actions, page.NextCursor, page.IncompleteReason
		}
	} else {
		status.ActionsError = "Command action history is unavailable."
	}
	if coverage, outputErr := a.OutputStore.Inspect(ctx, target); outputErr == nil {
		status.Output, status.OutputUnavailable = &coverage, false
	} else if errorCode(outputErr) != seam.CodeJobMissing || job.Process != nil {
		// Resource-recovery facts must remain inspectable when output is unreadable.
		// The resolution action independently refuses any non-missing output error.
		status.OutputError = string(errorCode(outputErr))
	}
	status.CanCancel = job.State != seam.JobTerminal && !a.closing.Load() &&
		job.Producer.HostID == actor.Endpoint.HostID && a.lookup(target) != nil
	if e := a.lookup(target); e != nil {
		select {
		case <-e.done:
			status.CanCancel = false // Only cleanup/terminal persistence remains.
		default:
		}
		if job.State != seam.JobTerminal {
			if notice, ok := e.rootExitNotice(); ok {
				status.RootExited = &notice
			}
		}
	}
	if job.State != seam.JobTerminal && a.Observe != nil && a.lookup(target) == nil {
		observation := a.Observe(ctx, job.Owner)
		status.OwnerObservation = &observation
	}
	status.ResourceResolutionUnavailable = a.resourceResolutionReason(job, actor, status.OwnerObservation)
	if status.ResourceResolutionUnavailable == "" && status.OutputError != "" && status.OutputError != string(seam.CodeJobMissing) {
		status.ResourceResolutionUnavailable = "retained_output_unavailable"
	}
	status.CanResolveRetainingResources = status.ResourceResolutionUnavailable == ""
	return status, nil
}

// ActionsPage reads history without making it a prerequisite for Stop or for
// the separately observed status. The target and caller remain exact.
func (a *Authority) ActionsPage(ctx context.Context, actor seam.JobControlActor, query seam.JobActionPageQuery) (seam.JobActionPage, error) {
	actor, err := a.QualifyJobActor(ctx, actor)
	if err != nil {
		return seam.JobActionPage{}, err
	}
	job, err := a.Store.Get(ctx, query.JobTarget)
	if err != nil {
		return seam.JobActionPage{}, err
	}
	if actor.Endpoint.PrincipalID == "" || actor.Endpoint.PrincipalID != job.Producer.PrincipalID || a.Owner.MachineID == "" || a.Owner.MachineID != job.Owner.MachineID {
		return seam.JobActionPage{}, problem(seam.CodeJobDenied, "command action history is outside the selected principal and machine")
	}
	reader, ok := a.Store.(seam.JobActionPageRepository)
	if !ok {
		return seam.JobActionPage{}, problem(seam.CodeRouteUnavailable, "command action history is unavailable")
	}
	return reader.ActionPage(ctx, query.JobTarget, query.Cursor, query.Limit)
}

func (a *Authority) Output(ctx context.Context, actor seam.JobControlActor, query seam.JobOutputQuery) (seam.JobOutputPage, error) {
	actor, err := a.QualifyJobActor(ctx, actor)
	if err != nil {
		return seam.JobOutputPage{}, err
	}
	query.JobTarget, err = a.resolveCurrentAttempt(ctx, actor, query.JobTarget)
	if err != nil {
		return seam.JobOutputPage{}, err
	}
	job, err := a.Store.Get(ctx, query.JobTarget)
	if err != nil {
		return seam.JobOutputPage{}, err
	}
	// Inspect the resolved executable, not free-form command text or requested
	// runtime. Direct wsl.exe uses the same host producer as runtime=wsl.
	executable := path.Base(strings.ReplaceAll(job.Command.Executable, "\\", "/"))
	query.DecodeWindowsText = query.DecodeWindowsText && strings.EqualFold(executable, "wsl.exe")
	return a.OutputStore.Read(ctx, query)
}

func (a *Authority) resolveCurrentAttempt(ctx context.Context, actor seam.JobControlActor, target seam.JobTarget) (seam.JobTarget, error) {
	if target.JobAttemptID != "" {
		return target, nil
	}
	lookup, ok := a.Store.(interface {
		Lookup(context.Context, seam.OpaqueID) (seam.JobRecord, error)
	})
	if !ok {
		return target, problem(seam.CodeRouteUnavailable, "job attempt lookup is unavailable")
	}
	job, err := lookup.Lookup(ctx, target.JobID)
	if err != nil {
		return target, err
	}
	if actor.Endpoint.PrincipalID == "" || job.Producer.PrincipalID != actor.Endpoint.PrincipalID {
		return target, problem(seam.CodeJobMissing, "job target was not found")
	}
	target.JobAttemptID = job.JobAttemptID
	a.Logger.DebugContext(ctx, "jobs query resolved current attempt", "module", "jobs", "job_id", target.JobID, "job_attempt_id", target.JobAttemptID, "cause", "attempt_id_omitted")
	return target, nil
}
