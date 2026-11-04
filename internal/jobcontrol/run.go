package jobcontrol

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) run(launchCtx context.Context, e *execution, spec seam.JobProcessSpec) {
	defer func() {
		a.releaseLaunch(e, spec)
		e.launchCancel()
		e.publishReady()
		close(e.done)
		a.mu.Lock()
		delete(a.live, e.job.JobTarget)
		a.mu.Unlock()
		a.wg.Done()
	}()
	ctx, cancel := durableContext()
	_, err := a.Store.BeginLaunch(ctx, e.job.JobTarget, a.Owner)
	cancel()
	if err != nil {
		a.recordError(e, "claim_launch", err)
		a.noProcess(e, "launch_not_admitted", err)
		return
	}
	ctx, cancel = durableContext()
	e.capture, err = a.OutputStore.Open(ctx, e.job.JobTarget, a.Owner)
	cancel()
	if err != nil {
		a.recordError(e, "open_output", err)
		a.noProcess(e, "output_unavailable_before_launch", err)
		return
	}
	p, launchErr := a.Launcher.Start(launchCtx, spec, e.capture.Offer)
	e.process = p
	if p == nil {
		e.publishReady()
		a.recordError(e, "create_process", launchErr)
		a.finishOutput(e, true)
		a.noProcess(e, "process_not_created", launchErr)
		return
	}
	ctx, cancel = durableContext()
	_, runningErr := a.Store.MarkRunning(ctx, e.job.JobTarget, a.Owner, p.Identity())
	cancel()
	e.publishReady()
	if launchErr != nil || runningErr != nil {
		a.recordError(e, "created_process_evidence", launchErr)
		a.recordError(e, "persist_running", runningErr)
		a.cleanup(e)
		exit, _ := p.Wait(context.Background())
		a.finishOutput(e, exit.OutputDrainComplete)
		a.settle(e, seam.JobSettlement{Outcome: seam.JobInterrupted, ReasonCode: "launch_evidence_incomplete", Exit: &exit})
		return
	}
	exit, waitErr := p.Wait(context.Background())
	if exit.GroupEmpty && exit.RootExited {
		e.processComplete.Store(true)
	}
	if waitErr != nil {
		a.recordError(e, "observe_process", waitErr)
	}
	if !exit.GroupEmpty || !exit.RootExited {
		// A live-group observation error leaves lifetime unchanged until this
		// owner records cleanup intent and closes the owned handles.
		a.cleanup(e)
	} else if closeErr := p.Close(); closeErr != nil {
		a.recordError(e, "close_terminal_handles", closeErr)
	}
	a.finishOutput(e, exit.OutputDrainComplete)
	a.settleObserved(e, exit)
}

// releaseLaunch frees launch-scoped resources once the group has ended. A group
// that could not be closed may still use them, so they are kept, never deleted.
func (a *Authority) releaseLaunch(e *execution, spec seam.JobProcessSpec) {
	if spec.Release == nil {
		return
	}
	if e.holdRelease.Load() {
		a.Logger.Warn("job launch resources kept: process group not confirmed ended", "job_id", e.job.JobID, "job_attempt_id", e.job.JobAttemptID, "cause", "process group not confirmed ended", "effect", "launch temp resources kept on disk")
		return
	}
	spec.Release()
	a.Logger.Debug("job launch resources released", "job_id", e.job.JobID, "job_attempt_id", e.job.JobAttemptID)
}

func (a *Authority) cleanup(e *execution) {
	e.shutdown.Store(true)
	ctx, cancel := durableContext()
	_, err := a.Store.MarkShutdown(ctx, e.job.JobTarget, a.Owner)
	cancel()
	a.recordError(e, "persist_cleanup_intent", err)
	// Even if the job file write failed, deliberately terminate only our own group;
	// the durable unresolved record must remain uncertain, never successful.
	if e.process != nil {
		if err := e.process.Close(); err != nil {
			a.recordError(e, "cleanup_owned_process", err)
			e.holdRelease.Store(true)
			// Do not accumulate possibly unclosed groups through new admissions.
			a.closing.Store(true)
		}
	}
}

func (a *Authority) finishOutput(e *execution, drained bool) {
	if e.capture == nil {
		return
	}
	// This execution keeps its bounded admission slot until its output worker
	// has actually finished. A short observer timeout must not leak detached
	// writers while repeated new jobs grow memory beyond the active-job bound.
	_, err := e.capture.Finish(context.Background(), drained)
	a.recordError(e, "finalize_output", err)
}

func (a *Authority) noProcess(e *execution, reason string, cause error) {
	ctx, cancel := durableContext()
	job, err := a.Store.Get(ctx, e.job.JobTarget)
	cancel()
	if err != nil {
		a.recordError(e, "read_unlaunched_job", err)
		return
	}
	settlement := seam.JobSettlement{Outcome: seam.JobFailed, ReasonCode: reason, NoProcessCreated: true}
	if cause != nil {
		settlement.Cause = cause.Error()
	}
	if job.CancelRequested {
		settlement.Outcome, settlement.ReasonCode = seam.JobCancelled, "cancelled_before_creation"
	}
	if job.ShutdownRequested || e.shutdown.Load() {
		settlement.Outcome, settlement.ReasonCode = seam.JobInterrupted, "shutdown_before_creation"
	}
	a.settle(e, settlement)
}

func (a *Authority) settleObserved(e *execution, exit seam.JobProcessExit) {
	// A concurrent cancel may win the store transaction after the first read.
	// Retry only this local evidence classification, never any process effect.
	for i := 0; i < 3; i++ {
		ctx, cancel := durableContext()
		job, err := a.Store.Get(ctx, e.job.JobTarget)
		cancel()
		if err != nil {
			a.recordError(e, "read_observed_job", err)
			return
		}
		outcome, reason := seam.JobInterrupted, "group_observation_incomplete"
		if exit.RootExited && exit.GroupEmpty && exit.RootExitCode != nil {
			switch {
			case job.ShutdownRequested || e.shutdown.Load():
				outcome, reason = seam.JobInterrupted, "host_shutdown_observed"
			case job.CancelRequested:
				outcome, reason = seam.JobCancelled, "cancel_requested_group_stopped"
			case *exit.RootExitCode == 0:
				outcome, reason = seam.JobSucceeded, "root_zero_group_empty"
			default:
				outcome, reason = seam.JobFailed, "root_nonzero_group_empty"
			}
		}
		if a.settle(e, seam.JobSettlement{Outcome: outcome, ReasonCode: reason, Exit: &exit}) {
			return
		}
	}
}

func (a *Authority) settle(e *execution, evidence seam.JobSettlement) bool {
	ctx, cancel := durableContext()
	job, err := a.Store.Settle(ctx, e.job.JobTarget, a.Owner, evidence)
	cancel()
	if err != nil {
		a.recordError(e, "persist_terminal", err)
		return false
	}
	a.finishActions(job)
	a.observeTerminal(job, e.transferred != nil)
	return true
}
