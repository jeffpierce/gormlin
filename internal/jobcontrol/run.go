package jobcontrol

import (
	"context"
	"errors"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) run(launchCtx context.Context, e *execution, spec seam.JobProcessSpec) {
	e.resources = seam.JobProcessSpec{TempDir: spec.TempDir, Release: spec.Release}
	// Ownership ends only after both cleanup and terminal persistence succeed.
	e.holdRelease.Store(true)
	defer func() {
		if !e.escapedCancel {
			a.releaseLaunch(e)
		}
		if e.holdRelease.Load() {
			a.persistCleanupSnapshot(e, !e.escapedCancel)
		}
		e.launchCancel()
		e.publishReady()
		close(e.done)
		a.mu.Lock()
		if !e.holdRelease.Load() {
			delete(a.live, e.job.JobTarget)
		}
		a.mu.Unlock()
		if e.holdRelease.Load() && !a.closing.Load() {
			// This Add precedes wg.Done: shutdown joins executions before controls.
			a.controls.Add(1)
			go a.retryOwnedCleanup(e)
		}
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
	ctx, cancel = outputOpenContext(launchCtx)
	e.capture, err = a.OutputStore.Open(ctx, e.job.JobTarget, a.Owner)
	cancel()
	if err != nil {
		a.recordError(e, "open_output", err)
		a.noProcess(e, "output_unavailable_before_launch", err)
		return
	}
	if spec.BeforeLaunch != nil {
		recheckErr := spec.BeforeLaunch(launchCtx)
		// A stop or shutdown may have arrived while the check was in flight.
		if err := launchCtx.Err(); err != nil {
			e.publishReady()
			a.finishOutput(e, true, true)
			a.noProcess(e, "cancelled_before_creation", err)
			return
		}
		if recheckErr != nil {
			e.publishReady()
			a.finishOutput(e, true, true)
			a.refuseLaunchGrant(e, recheckErr)
			return
		}
		// The guard is single use and belongs to this owner, not the launcher.
		spec.BeforeLaunch = nil
	}
	spec.Job = e.job.JobTarget
	p, launchErr := a.Launcher.Start(launchCtx, spec, e.capture.Offer)
	e.process = p
	if p == nil {
		e.publishReady()
		a.recordError(e, "create_process", launchErr)
		a.finishOutput(e, true, true)
		a.noProcess(e, creationReason(launchErr, "process_not_created"), launchErr)
		return
	}
	var runningErr error
	if launchErr == nil {
		ctx, cancel = durableContext()
		_, runningErr = a.Store.MarkRunning(ctx, e.job.JobTarget, a.Owner, p.Identity())
		cancel()
	}
	e.publishReady()
	if launchErr != nil || runningErr != nil {
		a.recordError(e, "created_process_evidence", launchErr)
		a.recordError(e, "persist_running", runningErr)
		a.persistCreatedFailure(e, errors.Join(launchErr, runningErr))
		exit := a.cleanup(e, nil)
		e.processComplete.Store(exit.RootExited && exit.GroupEmpty)
		a.finishOutput(e, exit.OutputDrainComplete, exit.GroupEmpty)
		a.settle(e, seam.JobSettlement{Outcome: seam.JobInterrupted, ReasonCode: creationReason(launchErr, "launch_evidence_incomplete"), Cause: errors.Join(launchErr, runningErr).Error(),
			ExternalOutcomeUnconfirmed: errors.Is(launchErr, seam.ErrJobProcessExternalOutcomeUnknown), Exit: &exit})
		return
	}
	exit, waitErr := p.Wait(context.Background())
	if a.finishEscapedCancellation(e, exit, waitErr) {
		return
	}
	if exit.GroupEmpty && exit.RootExited {
		e.processComplete.Store(true)
	}
	if waitErr != nil {
		a.recordError(e, "observe_process", waitErr)
	}
	if !exit.GroupEmpty || !exit.RootExited {
		// A live-group observation error leaves lifetime unchanged until this
		// owner records cleanup intent and closes the owned handles.
		// Wait is immutable; cleanup may add newer exact-handle proof.
		exit = a.cleanup(e, &exit)
	} else if closeErr := closeOwned(p); closeErr != nil {
		e.closeFailed.Store(true)
		retainCloseFailure(e, closeErr)
		if errors.Is(closeErr, seam.ErrJobProcessExternalOutcomeUnknown) {
			e.externalUnconfirmed.Store(true)
		}
		e.cleanupUnobservable.Store(seam.JobCleanupUnobservable(closeErr) || errors.Is(closeErr, errOwnedProcessCallPanicked))
		a.recordProcessError(e, "close_terminal_handles", closeErr)
	}
	a.finishOutput(e, exit.OutputDrainComplete, exit.GroupEmpty)
	a.settleObserved(e, exit)
}

// releaseLaunch frees launch-scoped resources once the group has ended. A group
// that could not be closed may still use them, so they are kept, never deleted.
func (a *Authority) releaseLaunch(e *execution) bool {
	if e.externalUnconfirmed.Load() || e.cleanupEvidencePending || e.closeFailed.Load() {
		e.holdRelease.Store(true)
		return false
	}
	if e.process != nil && !e.processComplete.Load() {
		e.holdRelease.Store(true)
		a.Logger.Warn("job launch resources kept: process group not confirmed ended", "job_id", e.job.JobID, "job_attempt_id", e.job.JobAttemptID, "cause", "process group not confirmed ended", "effect", "launch temp resources kept on disk")
		return false
	}
	e.releaseOnce.Do(func() {
		if e.resources.Release != nil {
			e.resources.Release()
		}
	})
	if e.resources.TempDir != "" {
		_, err := os.Lstat(e.resources.TempDir)
		if !errors.Is(err, os.ErrNotExist) {
			e.holdRelease.Store(true)
			a.Logger.Warn("job launch temp cleanup unresolved", "job_id", e.job.JobID, "job_attempt_id", e.job.JobAttemptID,
				"effect", "job retained for cleanup retry", "absence_confirmed", false)
			return false
		}
		a.Logger.Debug("job launch temp absence confirmed", "job_id", e.job.JobID, "job_attempt_id", e.job.JobAttemptID)
	}
	return true
}

func (a *Authority) cleanup(e *execution, prior *seam.JobProcessExit) seam.JobProcessExit {
	ctx, cancel := context.WithTimeout(context.Background(), seam.JobPipeDrainTimeout)
	defer cancel()
	return a.cleanupWithContext(ctx, e, prior)
}

func (a *Authority) cleanupWithContext(observeCtx context.Context, e *execution, prior *seam.JobProcessExit) seam.JobProcessExit {
	e.shutdown.Store(true)
	ctx, cancel := durableContext()
	_, err := a.Store.MarkShutdown(ctx, e.job.JobTarget, a.Owner)
	cancel()
	a.recordError(e, "persist_cleanup_intent", err)
	// Even if the job file write failed, deliberately terminate only our own group;
	// the durable unresolved record must remain uncertain, never successful.
	if e.process != nil {
		if err := closeOwned(e.process); err != nil {
			retainCloseFailure(e, err)
			e.closeFailed.Store(true)
			e.holdRelease.Store(true)
			// The affected job retains its capacity; unrelated admitted slots remain usable.
			e.cleanupUnobservable.Store(seam.JobCleanupUnobservable(err) || errors.Is(err, errOwnedProcessCallPanicked))
			if errors.Is(err, seam.ErrJobProcessExternalOutcomeUnknown) {
				e.externalUnconfirmed.Store(true)
			}
			a.recordProcessError(e, "cleanup_owned_process", err)
		}
		exit, err := seam.ObserveJobCleanup(observeCtx, e.process)
		exit = mergeCleanupEvidence(prior, exit)
		e.processComplete.Store(exit.RootExited && exit.GroupEmpty)
		a.recordProcessError(e, "observe_cleanup", err)
		return exit
	}
	return mergeCleanupEvidence(prior, seam.JobProcessExit{})
}

func (a *Authority) finishOutput(e *execution, drained, quiescent bool) {
	if e.capture == nil {
		return
	}
	if !quiescent {
		// Finish closes Offer permanently; a reader or callback may still own
		// bytes until process cleanup proves the output callbacks have joined.
		e.outputPending = true
		e.outputAwaitingQuiescence = true
		e.holdRelease.Store(true)
		return
	}
	// This execution keeps its bounded admission slot until its output worker
	// has actually finished. A short observer timeout must not leak detached
	// writers while repeated new jobs grow memory beyond the active-job bound.
	_, err := e.capture.Finish(context.Background(), drained)
	e.outputPending = err != nil
	a.recordError(e, "finalize_output", err)
}

func (a *Authority) noProcess(e *execution, reason string, cause error) {
	settlement := seam.JobSettlement{Outcome: seam.JobFailed, ReasonCode: reason, NoProcessCreated: true}
	if cause != nil {
		settlement.Cause = cause.Error()
	}
	e.pendingSettlement = &settlement
	e.awaitCancelRecord() // a stop acts first and records after: read the record once it is written
	ctx, cancel := durableContext()
	job, err := a.Store.Get(ctx, e.job.JobTarget)
	cancel()
	if err != nil {
		a.recordError(e, "read_unlaunched_job", err)
		return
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
	// Preserve the exact observation before any repository read can fail. The
	// recovery owner must classify this evidence later, not replace it with nil.
	e.pendingSettlement = &seam.JobSettlement{Outcome: seam.JobInterrupted,
		ReasonCode: "observed_settlement_pending", Exit: &exit}
	// A concurrent cancel may win the store transaction after the first read.
	// Retry only this local evidence classification, never any process effect.
	for i := 0; i < 3; i++ {
		e.awaitCancelRecord() // a stop acts first and records after: read the record once it is written
		ctx, cancel := durableContext()
		job, err := a.Store.Get(ctx, e.job.JobTarget)
		cancel()
		if err != nil {
			a.recordError(e, "read_observed_job", err)
			return
		}
		settlement := observedSettlement(job, exit, e.shutdown.Load())
		if e.killSent.Load() && !job.CancelRequested && !job.ShutdownRequested && !e.shutdown.Load() &&
			(settlement.Outcome == seam.JobSucceeded || settlement.Outcome == seam.JobFailed) {
			// The stop's process effect happened but its record never reached the job file, so
			// a cancelled outcome would lack the intent the writer requires. Say what is known.
			settlement.Outcome, settlement.ReasonCode = seam.JobInterrupted, "cancel_requested_record_missing"
			a.Logger.Warn("job outcome left interrupted: stop record missing", "receipt", true, "job_id", e.job.JobID,
				"job_attempt_id", e.job.JobAttemptID, "cause", "the stop was issued but its record was not saved")
		}
		if a.settle(e, settlement) {
			return
		}
	}
}

func observedSettlement(job seam.JobRecord, exit seam.JobProcessExit, shutdown bool) seam.JobSettlement {
	outcome, reason := seam.JobInterrupted, "group_observation_incomplete"
	if exit.RootExited && exit.GroupEmpty {
		switch {
		case job.ShutdownRequested || shutdown:
			outcome, reason = seam.JobInterrupted, "host_shutdown_observed"
		case job.CancelRequested:
			outcome, reason = seam.JobCancelled, "cancel_requested_group_stopped"
		case exit.RootExitCode == nil:
			// Group end does not manufacture an exit status.
		case *exit.RootExitCode == 0:
			outcome, reason = seam.JobSucceeded, "root_zero_group_empty"
		default:
			outcome, reason = seam.JobFailed, "root_nonzero_group_empty"
		}
	}
	return seam.JobSettlement{Outcome: outcome, ReasonCode: reason, Exit: &exit}
}

func (a *Authority) settle(e *execution, evidence seam.JobSettlement) bool {
	evidence.ExternalOutcomeUnconfirmed = evidence.ExternalOutcomeUnconfirmed || e.externalUnconfirmed.Load()
	e.pendingSettlement = &evidence
	if e.outputPending {
		e.holdRelease.Store(true)
		return false
	}
	if !a.releaseLaunch(e) {
		return false
	}
	ctx, cancel := durableContext()
	job, err := a.Store.Settle(ctx, e.job.JobTarget, a.Owner, evidence)
	cancel()
	if err != nil {
		e.holdRelease.Store(true)
		a.recordError(e, "persist_terminal", err)
		return false
	}
	e.pendingSettlement = nil
	e.holdRelease.Store(false)
	a.finishActions(job)
	a.observeTerminal(job, a.endsInForeground(e))
	return true
}
