package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// goalChildJobTimeout bounds the goal work of one job's terminal observation.
const goalChildJobTimeout = 30 * time.Second

// composeGoalChildJobs makes a background command job started by a goal-bound
// tool call child work of that goal: the job is linked before it launches, and
// its end is recorded on the child and continues a goal parked on it. The
// returned goal recovery first resolves linked jobs that ended while no
// observer was composed (a restart interrupts them before goals compose), then
// recovers unbound continuations.
func composeGoalChildJobs(lifetime context.Context, jobs *jobcontrol.Authority, store *conversation.Store, goals *goalruntime.Runtime,
	selectRoute goalruntime.GoalContinuationSelection, principal, standing seam.OpaqueID, log *slog.Logger) (func(context.Context) error, func(context.Context) error, <-chan struct{}) {
	retryNeeded := make(chan struct{}, 1)
	recoverContinuations := func(ctx context.Context) error {
		return goals.RecoverUnboundContinuations(ctx, lifetime, store, principal, standing, selectRoute)
	}
	var read goalruntime.ChildJobReader
	retryChildWakes := func(ctx context.Context) error {
		if read == nil {
			return goals.RetryChildJobWakes(ctx, lifetime, store, selectRoute)
		}
		return goals.ReconcileChildJobs(ctx, lifetime, store, read, selectRoute)
	}
	if jobs == nil {
		return recoverContinuations, retryChildWakes, retryNeeded
	}
	jobs.SetAdmissionLink(goalChildJobLink(goals))
	observeEnd := func(job seam.JobRecord) {
		ctx, cancel := context.WithTimeout(lifetime, goalChildJobTimeout)
		defer cancel()
		if err := goals.ObserveChildJobTerminal(ctx, lifetime, store, job, selectRoute); err != nil && lifetime.Err() == nil {
			log.Warn("goal child job terminal observation failed", "effect", "goal_not_advanced_by_that_job_result", "module", "goals", "job_id", job.JobID,
				"job_attempt_id", job.JobAttemptID, "outcome", job.Outcome, "cause", err.Error())
			select {
			case retryNeeded <- struct{}{}:
			default:
			}
		}
	}
	jobs.SetTerminalObserver(observeEnd)
	goals.SetCommandJobTagging(commandJobLookup(jobs), observeEnd)
	read = func(ctx context.Context, target seam.JobTarget) (seam.JobRecord, bool, error) {
		record, err := jobs.Store.Get(ctx, target)
		var coded interface{ JobErrorCode() seam.Code }
		if errors.As(err, &coded) && coded.JobErrorCode() == seam.CodeJobMissing {
			return seam.JobRecord{}, false, nil
		}
		return record, err == nil, err
	}
	return func(ctx context.Context) error {
		if err := goals.ReconcileChildJobs(ctx, lifetime, store, read, selectRoute); err != nil && ctx.Err() == nil {
			log.Warn("goal child job reconciliation incomplete", "module", "goals", "cause", err.Error())
		}
		return recoverContinuations(ctx)
	}, retryChildWakes, retryNeeded
}

// goalChildJobLink links a background job by spawn_agent's rule: only a tool
// call whose accepted operation runs under a goal snapshot links, to that exact
// parent operation and the goal revision it captured (or was adopted at, when
// the same operation created the goal earlier in the turn).
func goalChildJobLink(goals *goalruntime.Runtime) jobcontrol.AdmissionLink {
	return func(ctx context.Context, job seam.JobRecord) error {
		goal, err := tools.CurrentGoalExecution(ctx, tools.ExecutionContextFrom(ctx), goals)
		if err != nil || goal == nil {
			return err
		}
		if goal.OperationID != job.Producer.OperationID {
			return fmt.Errorf("background job operation %s differs from the goal-bound tool call operation", job.Producer.OperationID)
		}
		linked, found, err := goals.LinkGoalChildJobToParentOperation(ctx, goal.OperationID, job.JobTarget)
		if err != nil || !found {
			return err
		}
		if linked.GoalID != goal.GoalID || linked.GoalRevision != goal.GoalRevision || linked.StandingAgentID != goal.StandingAgentID {
			return errors.New("job goal inheritance differs from the accepted parent snapshot")
		}
		return nil
	}
}

// commandJobLookup reads a command job by the job id alone, for a goal tag. A
// job store without that read, or an id no command job has, finds nothing.
func commandJobLookup(jobs *jobcontrol.Authority) goalruntime.CommandJobLookup {
	lookup, ok := jobs.Store.(interface {
		Lookup(context.Context, seam.OpaqueID) (seam.JobRecord, error)
	})
	return func(ctx context.Context, id seam.OpaqueID) (seam.JobRecord, bool, error) {
		if !ok {
			return seam.JobRecord{}, false, nil
		}
		record, err := lookup.Lookup(ctx, id)
		var coded interface{ JobErrorCode() seam.Code }
		if errors.As(err, &coded) && coded.JobErrorCode() == seam.CodeJobMissing {
			return seam.JobRecord{}, false, nil
		}
		return record, err == nil, err
	}
}
