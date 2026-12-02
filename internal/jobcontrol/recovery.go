package jobcontrol

import (
	"context"
	"log/slog"
	"sort"
	"strings"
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
	return a.recover(ctx, true)
}

func (a *Authority) recover(ctx context.Context, retryUnknown bool) (RecoveryResult, error) {
	a.recoverMu.Lock()
	defer a.recoverMu.Unlock()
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
		if e := a.lookup(job.JobTarget); e != nil {
			select {
			case <-e.done:
				if e.holdRelease.Load() {
					if err := a.recoverOwned(ctx, e, retryUnknown); err != nil {
						retainUnresolved(&result, job, err.Error())
					}
				}
			default:
			}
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
		// One INFO when this job's owner observation first appears or changes; the
		// background pass that repeats it logs the same observation at DEBUG.
		a.repeats.Fail(a.Logger, slog.LevelInfo, "owner:"+string(job.JobAttemptID), observation.State+"/"+observation.Reason, "job restart owner observed",
			"receipt", true, "job_id", job.JobID, "job_attempt_id", job.JobAttemptID, "owner_pid", job.Owner.PID,
			"owner_creation_token", job.Owner.CreationToken, "owner_state", observation.State,
			"reason", observation.Reason, "automatic_relaunch", false)
		if observation.State != "dead" {
			retainUnresolved(&result, job, "owner_"+observation.State+"_"+observation.Reason)
			a.logTempHeld(job, "owner_not_confirmed_dead")
			continue
		}
		if job.Exit != nil && !job.Exit.GroupEmpty && len(job.Exit.EscapedSurvived) != 0 {
			settled, err := a.recoverEscapedCancellation(ctx, job)
			if err != nil {
				retainUnresolved(&result, job, err.Error())
				a.logTempHeld(job, "escaped_descendants_unconfirmed")
				continue
			}
			a.finishActions(settled)
			a.observeTerminal(settled, false)
			result.Interrupted++
			continue
		}
		// A container job whose owner is gone settles like any other; what could not be
		// confirmed is recorded as its cause (Store.Settle) and named in one WARN.
		unconfirmed := seam.JobExternalOutcomeUnresolved(job)
		if unconfirmed {
			a.warnLeftoverContainer(job)
		}
		if job.State == seam.JobStarting && job.Process == nil && job.ReasonCode != "launch_cleanup_pending_no_process" {
			// Creation may have happened before its exact identity could be saved.
			// Missing identity is not evidence that no process used LaunchTemp.
			retainUnresolved(&result, job, "launch_process_identity_unrecorded")
			a.logTempHeld(job, "launch_process_identity_unrecorded")
			continue
		}

		groupEnded := job.Exit != nil && job.Exit.RootExited && job.Exit.GroupEmpty
		// The reason the settled record carries. A job whose owner is gone and
		// whose process group has ended says which ending it was.
		settleReason := "previous_owner_confirmed_dead"
		if job.Process != nil && !groupEnded && a.KillOrphan != nil {
			outcome, orphanErr := a.KillOrphan(ctx, *job.Process)
			// A cause keeps the record held with the reason it could not be
			// decided; an empty cause means the group ended and the record
			// settles once instead of being held for the life of the host.
			cause := orphanCause(outcome, orphanErr)
			if cause != "" {
				if ctx.Err() != nil {
					retainUnresolved(&result, job, "context_canceled")
					return result, ctx.Err()
				}
				retainUnresolved(&result, job, cause)
				a.logTempHeld(job, cause)
				a.repeats.Fail(a.Logger, slog.LevelWarn, "orphan:"+string(job.JobAttemptID), cause, "orphaned job process unresolved", "receipt", true, "job_id", job.JobID,
					"job_attempt_id", job.JobAttemptID, "pid", job.Process.PID,
					"creation_token", job.Process.CreationToken, "pgid", job.Process.PID,
					"cause", cause, "kill_requested", outcome.Killed, "effect", "the process may still be running; checked again in the background with growing waits")
				continue
			}
			settleReason = orphanSettleReason(outcome)
			a.repeats.Clear("orphan:" + string(job.JobAttemptID))
			a.Logger.Info("orphaned job process reconciled", "receipt", true, "job_id", job.JobID,
				"job_attempt_id", job.JobAttemptID, "pid", job.Process.PID,
				"creation_token", job.Process.CreationToken, "pgid", job.Process.PID,
				"owner_pid", job.Owner.PID, "owner_state", observation.State,
				"decision", outcome.Cause, "group_ended", outcome.Ended,
				"kill_requested", outcome.Killed,
				"effect", "the process group ended; this job settles once and is not revisited",
				"automatic_relaunch", false)
		}
		if job.Process != nil && !groupEnded && a.KillOrphan == nil {
			retainUnresolved(&result, job, "orphan_observer_unavailable")
			a.logTempHeld(job, "orphan_observer_unavailable")
			a.repeats.Fail(a.Logger, slog.LevelWarn, "orphan:"+string(job.JobAttemptID), "orphan_observer_unavailable", "orphaned job process unresolved", "receipt", true, "job_id", job.JobID,
				"job_attempt_id", job.JobAttemptID, "pid", job.Process.PID,
				"creation_token", job.Process.CreationToken, "cause", "orphan_observer_unavailable", "effect", "the process may still be running; no observer to check it")
			continue
		}
		if err := a.releaseOrphanTemp(job); err != nil {
			retainUnresolved(&result, job, "launch_temp_cleanup_failed")
			a.logTempHeld(job, "launch_temp_cleanup_failed")
			continue
		}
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
			Outcome: seam.JobInterrupted, ReasonCode: settleReason, Exit: job.Exit,
			ExternalOutcomeUnconfirmed: unconfirmed,
		})
		if settleErr != nil {
			return result, settleErr
		}
		a.repeats.Clear("owner:" + string(job.JobAttemptID))
		a.repeats.Clear("temp:" + string(job.JobAttemptID))
		a.finishActions(settled)
		a.observeTerminal(settled, false)
		result.Interrupted++
	}
	return result, nil
}

// ReconcileOrphans is the background pass over jobs a previous owner left
// unresolved. Nothing waits for it (the host starts it on its own goroutine) and
// it never relaunches an intent. A pass that finds the same unresolved set waits
// twice as long before the next one (1 s up to 30 s); a changed set starts again
// at 1 s. It logs one INFO per decision (started holding N, the set changed, all
// resolved), never one per tick. Cancellation returns the latest set.
func (a *Authority) ReconcileOrphans(ctx context.Context) (RecoveryResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var latest RecoveryResult
	delay, held, signature := orphanPassFirst, false, ""
	for {
		started := time.Now()
		result, err := a.recover(ctx, false)
		if err == nil {
			latest = result
		} else if ctx.Err() != nil {
			return result, ctx.Err()
		} else {
			a.repeats.Fail(a.Logger, slog.LevelWarn, "pass", string(errorCode(err)), "job orphan reconciliation pass failed", "receipt", true, "cause", errorCode(err), "effect", "orphans not reconciled this pass; checked again in the background with growing waits")
			if delay *= 2; delay > orphanPassMax {
				delay = orphanPassMax
			}
		}
		if err == nil {
			a.repeats.Clear("pass")
			next := unresolvedSignature(result)
			switch {
			case len(result.Unresolved) == 0 && held:
				a.Logger.Info("job orphan reconciliation finished", "receipt", true, "decision", "all_resolved", "interrupted", result.Interrupted)
			case len(result.Unresolved) != 0 && (!held || next != signature):
				a.Logger.Info("job orphan reconciliation holding", "receipt", true, "decision", map[bool]string{true: "set_changed", false: "started"}[held],
					"held", result.Held, "interrupted", result.Interrupted, "pass_ms", time.Since(started).Milliseconds(),
					"effect", "checked again in the background; nothing waits for it")
				delay = orphanPassFirst
			default:
				if delay *= 2; delay > orphanPassMax {
					delay = orphanPassMax
				}
			}
			held, signature = len(result.Unresolved) != 0, next
			if !held {
				return result, nil
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return latest, ctx.Err()
		case <-timer.C:
		}
	}
}

// Variables so a test can shorten the waits.
var (
	orphanPassFirst = time.Second
	orphanPassMax   = 30 * time.Second
)

// unresolvedSignature names the unresolved set (attempt and cause) so a pass can tell
// whether anything changed since the last one.
func unresolvedSignature(result RecoveryResult) string {
	parts := make([]string, 0, len(result.Unresolved))
	for _, u := range result.Unresolved {
		parts = append(parts, string(u.Target.JobAttemptID)+"="+u.Cause)
	}
	sort.Strings(parts)
	return strings.Join(parts, ";")
}

// warnLeftoverContainer is the background check's one line for a container job whose owner
// ended: the job is settled, and a person can stop the named container if it is still there.
func (a *Authority) warnLeftoverContainer(job seam.JobRecord) {
	name := ""
	if args := job.Command.Argv; len(args) >= 4 && args[0] == "run" && args[1] == "--rm" && args[2] == "--name" {
		name = args[3]
	}
	a.Logger.Warn("job container completion unconfirmed after restart", "receipt", true, "job_id", job.JobID,
		"job_attempt_id", job.JobAttemptID, "container", name, "decision", "settled_with_cause",
		"effect", "the job is recorded as ended; a leftover container with this name may still be running")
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
