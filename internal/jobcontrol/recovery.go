package jobcontrol

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type RecoveryResult struct {
	Inspected   int             `json:"inspected"`
	Interrupted int             `json:"interrupted"`
	Held        int             `json:"held"`
	Unresolved  []UnresolvedJob `json:"unresolved,omitempty"`
}

type UnresolvedJob struct {
	Target  seam.JobTarget            `json:"target"`
	Owner   seam.HostProcessIdentity  `json:"owner"`
	Process *seam.HostProcessIdentity `json:"process,omitempty"`
	Cause   string                    `json:"cause"`
}

// Recover is an explicit boot pass over unresolved records. It never recreates
// an OS handle from a numeric PID and never relaunches an accepted intent. Exact
// owner death is necessary before any old job is settled as interrupted.
func (a *Authority) Recover(ctx context.Context) (RecoveryResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var result RecoveryResult
	jobs, err := a.Store.Active(ctx)
	if err != nil {
		return result, err
	}
	for _, job := range jobs {
		result.Inspected++
		if ctx.Err() != nil {
			retainUnresolved(&result, job, "context_canceled")
			return result, ctx.Err()
		}
		if a.lookup(job.JobTarget) != nil {
			continue
		}
		observation := seam.HostProcessObservation{State: "unavailable", Reason: "observer_unavailable"}
		if a.Observe != nil {
			observation = a.Observe(ctx, job.Owner)
		}
		if ctx.Err() != nil {
			retainUnresolved(&result, job, "context_canceled")
			return result, ctx.Err()
		}
		a.Logger.Info("job restart owner observed", "receipt", true, "job_id", job.JobID,
			"job_attempt_id", job.JobAttemptID, "owner_pid", job.Owner.PID,
			"owner_creation_token", job.Owner.CreationToken, "owner_state", observation.State,
			"reason", observation.Reason, "automatic_relaunch", false)
		if observation.State != "dead" {
			retainUnresolved(&result, job, "owner_"+observation.State+"_"+observation.Reason)
			a.logTempHeld(job, "owner_not_confirmed_dead")
			continue
		}
		if job.Process != nil && a.KillOrphan != nil {
			killed, orphanErr := a.KillOrphan(ctx, *job.Process)
			if orphanErr != nil {
				if ctx.Err() != nil {
					retainUnresolved(&result, job, "context_canceled")
					return result, ctx.Err()
				}
				cause := string(errorCode(orphanErr))
				var reason interface{ OrphanRecoveryReason() string }
				if errors.As(orphanErr, &reason) && reason.OrphanRecoveryReason() != "" {
					cause = reason.OrphanRecoveryReason()
				}
				retainUnresolved(&result, job, cause)
				a.logTempHeld(job, cause)
				a.repeats.Fail(a.Logger, slog.LevelWarn, "orphan:"+string(job.JobAttemptID), cause, "orphaned job process unresolved", "receipt", true, "job_id", job.JobID,
					"job_attempt_id", job.JobAttemptID, "pid", job.Process.PID,
					"creation_token", job.Process.CreationToken, "pgid", job.Process.PID,
					"cause", cause, "kill_requested", killed, "effect", "the process may still be running; retried every second")
				continue
			}
			a.repeats.Clear("orphan:" + string(job.JobAttemptID))
			a.Logger.Info("orphaned job process reconciled", "receipt", true, "job_id", job.JobID,
				"job_attempt_id", job.JobAttemptID, "pid", job.Process.PID,
				"creation_token", job.Process.CreationToken, "pgid", job.Process.PID,
				"root_state", map[bool]string{true: "alive_group_killed", false: "not_alive_or_group_empty"}[killed],
				"kill_requested", killed,
				"automatic_relaunch", false)
		}
		if job.Process != nil && a.KillOrphan == nil {
			retainUnresolved(&result, job, "orphan_observer_unavailable")
			a.logTempHeld(job, "orphan_observer_unavailable")
			a.repeats.Fail(a.Logger, slog.LevelWarn, "orphan:"+string(job.JobAttemptID), "orphan_observer_unavailable", "orphaned job process unresolved", "receipt", true, "job_id", job.JobID,
				"job_attempt_id", job.JobAttemptID, "pid", job.Process.PID,
				"creation_token", job.Process.CreationToken, "cause", "orphan_observer_unavailable", "effect", "the process may still be running; no observer to check it")
			continue
		}
		a.releaseOrphanTemp(job)
		// Missing capture is possible for an intent whose process never launched;
		// output abandonment must never fabricate a process or a zero-length tail.
		if _, inspectErr := a.OutputStore.Inspect(ctx, job.JobTarget); inspectErr == nil {
			if _, err = a.OutputStore.Abandon(ctx, job.JobTarget); err != nil {
				return result, err
			}
		} else if errorCode(inspectErr) != seam.CodeJobMissing {
			return result, inspectErr
		}
		settled, settleErr := a.Store.Settle(ctx, job.JobTarget, job.Owner, seam.JobSettlement{
			Outcome: seam.JobInterrupted, ReasonCode: "previous_owner_confirmed_dead", Exit: job.Exit,
		})
		if settleErr != nil {
			return result, settleErr
		}
		a.finishActions(settled)
		a.observeTerminal(settled, false)
		result.Interrupted++
	}
	return result, nil
}

// ReconcileOrphans keeps unresolved exact identities under observation for the
// lifetime of ctx. It has no retry cap or operator retry door; cancellation
// returns the latest unresolved identity set without relaunching any intent.
func (a *Authority) ReconcileOrphans(ctx context.Context) (RecoveryResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var latest RecoveryResult
	for {
		result, err := a.Recover(ctx)
		if err == nil {
			latest = result
		} else if ctx.Err() != nil {
			return result, ctx.Err()
		} else {
			a.repeats.Fail(a.Logger, slog.LevelWarn, "pass", string(errorCode(err)), "job orphan reconciliation pass failed", "receipt", true, "cause", errorCode(err), "effect", "orphans not reconciled this pass; retried every second")
		}
		if err == nil {
			a.repeats.Clear("pass")
		}
		if err == nil && len(result.Unresolved) == 0 {
			return result, nil
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return latest, ctx.Err()
		case <-timer.C:
		}
	}
}

func retainUnresolved(result *RecoveryResult, job seam.JobRecord, cause string) {
	result.Held++
	var process *seam.HostProcessIdentity
	if job.Process != nil {
		copy := *job.Process
		process = &copy
	}
	result.Unresolved = append(result.Unresolved, UnresolvedJob{
		Target: job.JobTarget, Owner: job.Owner, Process: process, Cause: cause,
	})
}
