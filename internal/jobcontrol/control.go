package jobcontrol

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) Cancel(ctx context.Context, command seam.JobCancelCommand) (seam.JobCancelAdmission, error) {
	actor, err := a.QualifyJobActor(ctx, command.Actor)
	if err != nil {
		return seam.JobCancelAdmission{}, err
	}
	command.Actor = actor
	a.admitMu.RLock()
	defer a.admitMu.RUnlock()
	if a.closing.Load() {
		return seam.JobCancelAdmission{}, problem(seam.CodeJobDenied, "command-job owner is shutting down")
	}
	admission, err := a.Store.AdmitCancel(ctx, command)
	if err != nil || admission.Replayed || admission.Job.State == seam.JobTerminal {
		return admission, err
	}
	// At most 32 distinct actions per job and 16 active jobs are admitted by
	// the store. Each gets an independent worker; no bridge lane waits for OS.
	a.controls.Add(1)
	go func() { defer a.controls.Done(); a.executeCancel(admission) }()
	return admission, nil
}

func (a *Authority) executeCancel(admission seam.JobCancelAdmission) {
	job, action := admission.Job, admission.Action
	// Finish publication of any concurrently admitted execution before looking
	// for its owner. Release this barrier before any process or output wait.
	a.admitMu.Lock()
	e := a.lookup(job.JobTarget)
	a.admitMu.Unlock()
	if e == nil {
		ctx, cancel := durableContext()
		current, err := a.Store.Get(ctx, job.JobTarget)
		cancel()
		if err == nil && current.State == seam.JobTerminal {
			a.finishActions(current)
			return
		}
		a.action(job, action.Receipt.CommandID, seam.JobActionUnavailable, "owned_process_unavailable")
		return
	}
	e.launchCancel() // Stops creation only if native creation has not happened.
	<-e.ready
	select {
	case <-e.done:
		ctx, cancel := durableContext()
		current, err := a.Store.Get(ctx, job.JobTarget)
		cancel()
		if err == nil && current.State == seam.JobTerminal {
			a.finishActions(current)
		} else if err == nil {
			a.action(current, action.Receipt.CommandID, seam.JobActionUnavailable, "cleanup_recovery_pending")
		}
		return
	default:
	}
	if e.process == nil {
		<-e.done
		return // The launch owner commits the no-process cancellation and actions.
	}
	probe, stopProbe := context.WithCancel(context.Background())
	stopProbe()
	if observed, _ := e.process.Wait(probe); observed.RootExited && observed.GroupEmpty {
		// The durable job is not terminal yet. Leave control admission pending
		// for the execution owner's settlement instead of publishing a competing
		// completed-before-cancel claim from this process-only observation.
		return
	}
	ctx, cancel := durableContext()
	err := terminateOwned(ctx, e.process)
	cancel()
	if err != nil {
		if terminationRequestUnconfirmed(err) {
			// The native request may already have happened; retain the admitted
			// action for terminal observation rather than claiming failure.
			e.terminationEvidenceMu.Lock()
			if e.terminationUnconfirmed == nil {
				e.terminationUnconfirmed = make(map[seam.OpaqueID]error)
			}
			e.terminationUnconfirmed[action.Receipt.CommandID] = err
			e.terminationEvidenceMu.Unlock()
			a.recordProcessError(e, "terminate_request", err)
			return
		}
		a.recordProcessError(e, "terminate_request", err)
		a.action(job, action.Receipt.CommandID, seam.JobActionFailed, "termination_request_failed")
		return
	}
	a.action(job, action.Receipt.CommandID, seam.JobActionRequested, "termination_requested")
	// Group observation and action settlement belong to the execution owner.
	// This worker ends promptly after the native request, freeing its resources.
}

func (a *Authority) action(job seam.JobRecord, commandID seam.OpaqueID, state seam.JobActionState, reason string) {
	ctx, cancel := durableContext()
	_, err := a.Store.SetAction(ctx, job.JobTarget, commandID, job.Owner, state, reason)
	cancel()
	if err != nil {
		// A final observation may legitimately win. Verify that durable fact;
		// other failures remain warning receipts even with debug disabled.
		ctx, cancel = durableContext()
		prior, found, readErr := findControlAction(ctx, a.Store, job.JobTarget, commandID)
		cancel()
		if readErr == nil && found && prior.State != seam.JobActionAdmitted && prior.State != seam.JobActionRequested {
			return
		}
		a.Logger.Warn("job control progress persistence incomplete", "receipt", true, "job_id", job.JobID,
			"command_id", commandID, "requested_state", state, "reason", reason, "cause_code", errorCode(err), "effect", "action progress not saved; may repeat after restart")
	}
}

func (a *Authority) finishActions(job seam.JobRecord) {
	if job.State != seam.JobTerminal {
		return
	}
	ctx, cancel := durableContext()
	defer cancel()
	state, reason := seam.JobActionInterrupted, "job_outcome_interrupted"
	if job.Outcome == seam.JobCancelled {
		state, reason = seam.JobActionStopped, "job_cancelled_group_stopped"
		if job.Process == nil {
			reason = "cancelled_before_creation"
		}
	}
	if job.Outcome == seam.JobSucceeded || job.Outcome == seam.JobFailed {
		state, reason = seam.JobActionCompleted, "job_completed"
	}
	err := visitControlActions(ctx, a.Store, job.JobTarget, func(action seam.JobAction) {
		if (action.Receipt.Action == "" || action.Receipt.Action == "cancel") && (action.State == seam.JobActionAdmitted || action.State == seam.JobActionRequested) {
			a.action(job, action.Receipt.CommandID, state, reason)
		}
	})
	if err != nil {
		a.recordError(&execution{job: job}, "read_pending_actions", err)
	}
}

// Close starts owned shutdown once. A caller timeout stops waiting only; durable
// intent and owned cleanup continue. The host should keep the job files writable until
// it can observe a completed Close or report an explicitly incomplete shutdown.
func (a *Authority) Close(ctx context.Context) error {
	a.closeOnce.Do(func() { a.closing.Store(true); go a.shutdown() })
	select {
	case <-a.closed:
		// Shutdown may have retained exact owners. A repeated Close explicitly
		// retries their cleanup/persistence rather than replaying a stale verdict.
		if _, err := a.Recover(ctx); err != nil {
			return err
		}
		a.mu.Lock()
		unresolved := len(a.live)
		a.mu.Unlock()
		if unresolved != 0 {
			return problem(seam.CodeJobConflict, "command jobs stopped with unresolved process cleanup, output finalization, or terminal persistence; retained jobs require recovery")
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *Authority) shutdown() {
	a.admitMu.Lock()
	a.mu.Lock()
	entries := make([]*execution, 0, len(a.live))
	for _, e := range a.live {
		entries = append(entries, e)
	}
	if a.quotaCancel != nil {
		a.quotaCancel()
	}
	a.mu.Unlock()
	a.admitMu.Unlock()
	var cleanupDone = make(chan struct{}, len(entries))
	for _, e := range entries {
		go func(e *execution) {
			defer func() { cleanupDone <- struct{}{} }()
			if !e.processComplete.Load() {
				e.shutdown.Store(true)
				ctx, cancel := durableContext()
				_, err := a.Store.MarkShutdown(ctx, e.job.JobTarget, a.Owner)
				cancel()
				a.recordError(e, "persist_shutdown_intent", err)
			}
			e.launchCancel()
			<-e.ready
			if e.process != nil {
				a.recordError(e, "shutdown_owned_process", e.process.Close())
			}
		}(e)
	}
	for range entries {
		<-cleanupDone
	}
	a.wg.Wait()
	a.controls.Wait()
	close(a.closed)
}
