package jobcontrol

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An ended launch goroutine can still own unresolved process/temp cleanup or a
// terminal write. Keep that execution reachable until recovery completes it.
// Recover serializes this path and only enters after e.done publishes its facts.
func (a *Authority) recoverOwned(ctx context.Context, e *execution, retryUnknown bool) error {
	defer func() {
		if e.holdRelease.Load() && (retryUnknown || !e.cleanupUnobservable.Load()) {
			a.persistCleanupSnapshot(e, !e.escapedCancel)
		}
	}()
	if e.escapedCancel {
		if err := a.commitEscapedCancellation(ctx, e); err != nil {
			return err
		}
		a.mu.Lock()
		delete(a.live, e.job.JobTarget)
		a.mu.Unlock()
		return nil
	}
	a.acceptExternalUnknown(e) // a container whose completion is unconfirmed no longer holds the job open
	if e.cleanupEvidencePending {
		a.persistCleanupSnapshot(e, false)
		if e.cleanupEvidencePending {
			return fmt.Errorf("owned cleanup evidence remains unpersisted")
		}
	}
	if e.outputPending {
		if e.outputAwaitingQuiescence {
			if e.process == nil {
				return fmt.Errorf("owned output callbacks have no process owner")
			}
			if e.closeFailed.Load() && !errors.Is(e.cleanupCloseErr, errOwnedProcessCallPanicked) && !errors.Is(e.cleanupCloseErr, seam.ErrJobProcessReaderCloseUnconfirmed) {
				if err := closeOwned(e.process); err != nil {
					e.cleanupUnobservable.Store(seam.JobCleanupUnobservable(err) || errors.Is(err, errOwnedProcessCallPanicked))
					retainCloseFailure(e, err)
					if errors.Is(err, seam.ErrJobProcessExternalOutcomeUnknown) {
						e.externalUnconfirmed.Store(true)
					}
					return errors.Join(e.cleanupCloseErr, err)
				}
				e.closeFailed.Store(false)
			}
			// Numeric-PID fallback can prove a group gone, but cannot prove
			// this process owner's output callbacks have returned.
			exit, err := seam.ObserveJobCleanup(ctx, e.process)
			var prior *seam.JobProcessExit
			if e.pendingSettlement != nil {
				prior = e.pendingSettlement.Exit
			}
			exit = mergeCleanupEvidence(prior, exit)
			if e.pendingSettlement == nil {
				e.pendingSettlement = &seam.JobSettlement{Outcome: seam.JobInterrupted, ReasonCode: "observed_settlement_pending"}
			}
			e.pendingSettlement.Exit = &exit
			if externalOnly(err) && exit.RootExited && exit.GroupEmpty {
				e.pendingSettlement.ExternalOutcomeUnconfirmed, err = true, nil // the group ended; only the container's completion is unknown
			}
			if err != nil || !exit.RootExited || !exit.GroupEmpty {
				return errors.Join(err, fmt.Errorf("owned_output_callbacks_unconfirmed"))
			}
			e.processComplete.Store(true)
			e.outputAwaitingQuiescence = false
		}
		drained := e.pendingSettlement != nil && e.pendingSettlement.Exit != nil && e.pendingSettlement.Exit.OutputDrainComplete
		if _, err := e.capture.Finish(ctx, drained); err != nil {
			return fmt.Errorf("final output coverage remains unpersisted: %w", err)
		}
		e.outputPending = false
	}
	if e.cleanupUnobservable.Load() && !retryUnknown {
		return errors.Join(e.cleanupCloseErr, fmt.Errorf("owned cleanup outcome remains unobservable; explicit recovery required"))
	}
	if e.closeFailed.Load() && e.process != nil {
		if errors.Is(e.cleanupCloseErr, errOwnedProcessCallPanicked) || errors.Is(e.cleanupCloseErr, seam.ErrJobProcessReaderCloseUnconfirmed) {
			return e.cleanupCloseErr
		}
		if err := closeOwned(e.process); err != nil {
			e.cleanupUnobservable.Store(seam.JobCleanupUnobservable(err) || errors.Is(err, errOwnedProcessCallPanicked))
			retainCloseFailure(e, err)
			if errors.Is(err, seam.ErrJobProcessExternalOutcomeUnknown) {
				e.externalUnconfirmed.Store(true)
			}
			return errors.Join(e.cleanupCloseErr, err)
		}
		e.closeFailed.Store(false)
	}
	evidence := seam.JobSettlement{Outcome: seam.JobInterrupted, ReasonCode: "owned_cleanup_recovered", NoProcessCreated: e.process == nil}
	if e.pendingSettlement != nil {
		evidence = *e.pendingSettlement
	}
	if e.process != nil && !e.processComplete.Load() {
		exit, err := a.observeOwnedCleanup(ctx, e.process)
		exit = mergeCleanupEvidence(evidence.Exit, exit)
		evidence.Exit = &exit
		e.pendingSettlement = &evidence
		if externalOnly(err) && exit.RootExited && exit.GroupEmpty {
			evidence.ExternalOutcomeUnconfirmed, err = true, nil // the group ended; only the container's completion is unknown
		}
		if err != nil || !exit.RootExited || !exit.GroupEmpty {
			e.cleanupUnobservable.Store(seam.JobCleanupUnobservable(err))
			return errors.Join(err, fmt.Errorf("owned_group_end_unobservable"))
		}
		e.processComplete.Store(true)
	}
	e.pendingSettlement = &evidence
	if e.resources.TempDir != "" {
		job := e.job
		job.LaunchTemp = e.resources.TempDir
		if err := a.releaseOrphanTemp(job); err != nil {
			return err
		}
	}
	job, err := a.Store.Get(ctx, e.job.JobTarget)
	if err != nil {
		return err
	}
	// A prior cleanup write may hold stronger evidence than the interrupted
	// controller retained. Never erase it with a nil/incomplete settlement.
	if evidence.Exit == nil || (job.Exit != nil && job.Exit.RootExited && job.Exit.GroupEmpty &&
		(!evidence.Exit.RootExited || !evidence.Exit.GroupEmpty)) {
		evidence.Exit = job.Exit
	}
	if evidence.Exit == nil && e.process != nil && e.processComplete.Load() {
		exit, err := seam.ObserveJobCleanup(ctx, e.process)
		if err != nil {
			return fmt.Errorf("observe retained process cleanup: %w", err)
		}
		evidence.Exit = &exit
	}
	if evidence.Exit != nil {
		evidence.NoProcessCreated = false
		if evidence.ReasonCode == "observed_settlement_pending" || evidence.ReasonCode == "owned_cleanup_recovered" {
			external := evidence.ExternalOutcomeUnconfirmed
			evidence = observedSettlement(job, *evidence.Exit, e.shutdown.Load())
			evidence.ExternalOutcomeUnconfirmed = external
		}
	}
	if job.ShutdownRequested || e.shutdown.Load() {
		evidence.Outcome, evidence.ReasonCode = seam.JobInterrupted, "owned_cleanup_recovered_after_shutdown"
	} else if job.CancelRequested && (evidence.NoProcessCreated || (evidence.Exit != nil && evidence.Exit.RootExited && evidence.Exit.GroupEmpty)) {
		evidence.Outcome, evidence.ReasonCode = seam.JobCancelled, "cancel_requested_group_stopped"
	}

	if !a.settle(e, evidence) {
		return fmt.Errorf("owned_cleanup_or_terminal_write_unresolved")
	}
	a.mu.Lock()
	delete(a.live, e.job.JobTarget)
	a.mu.Unlock()
	return nil
}

func (a *Authority) retryOwnedCleanup(e *execution) {
	defer a.controls.Done()
	delay := time.Second
	for !a.closing.Load() && a.lookup(e.job.JobTarget) != nil {
		a.recoverMu.Lock()
		permanentReader := errors.Is(e.cleanupCloseErr, seam.ErrJobProcessReaderCloseUnconfirmed)
		if permanentReader {
			// The native reader-close result is immutable. Persist any pending
			// evidence, then leave output and the owner held for explicit review.
			if e.cleanupEvidencePending {
				a.persistCleanupSnapshot(e, false)
			}
			pending := e.cleanupEvidencePending
			a.recoverMu.Unlock()
			if !pending {
				return
			}
			time.Sleep(delay)
			if delay < 8*time.Second {
				delay *= 2
			}
			continue
		}
		retry := !e.cleanupUnobservable.Load() || e.outputPending || e.cleanupEvidencePending || e.externalUnconfirmed.Load()
		a.recoverMu.Unlock()
		if !retry {
			return
		}
		ctx, cancel := durableContext()
		var err error
		if e.escapedCancel {
			// A durable write may have committed despite returning an error.
			// Recover the exact owner even if Active now omits the record.
			a.recoverMu.Lock()
			if a.lookup(e.job.JobTarget) == e {
				err = a.recoverOwned(ctx, e, false)
			}
			a.recoverMu.Unlock()
		} else {
			_, err = a.recover(ctx, false)
		}
		cancel()
		if err != nil {
			a.recordError(e, "retry_owned_cleanup", err)
		}
		if a.lookup(e.job.JobTarget) == nil {
			return
		}
		time.Sleep(delay)
		if delay < 8*time.Second {
			delay *= 2
		}
	}
}

func (a *Authority) persistCleanupSnapshot(e *execution, observe bool) {
	recorder, ok := a.Store.(seam.JobCleanupRecorder)
	if !ok {
		e.cleanupEvidencePending = true
		a.Logger.Warn("job cleanup evidence not persisted", "job_id", e.job.JobID,
			"effect", "restart may require unresolved recovery", "cause", "cleanup recorder unavailable")
		return
	}
	var root *seam.HostProcessIdentity
	evidence := seam.JobSettlement{NoProcessCreated: e.process == nil}
	if e.pendingSettlement != nil {
		evidence = *e.pendingSettlement
	}
	if e.process != nil {
		identity := e.process.Identity()
		if identity.MachineID != "" && identity.PID != 0 && identity.CreationToken != "" {
			root = &identity
		}
		if observe {
			observeCtx, cancelObserve := context.WithTimeout(context.Background(), seam.JobPipeDrainTimeout)
			exit, observeErr := seam.ObserveJobCleanup(observeCtx, e.process)
			cancelObserve()
			a.recordProcessError(e, "observe_cleanup_evidence", observeErr)
			if evidence.Exit != nil || exit.RootExited || exit.GroupEmpty || exit.RootExitCode != nil || exit.OutputDrainComplete || !exit.ObservedAt.IsZero() {
				exit = mergeCleanupEvidence(evidence.Exit, exit)
				evidence.Exit = &exit
			}
		}
		evidence.ExternalOutcomeUnconfirmed = evidence.ExternalOutcomeUnconfirmed || e.externalUnconfirmed.Load()
		e.pendingSettlement = &evidence
	}
	ctx, cancel := durableContext()
	_, err := recorder.RecordCleanup(ctx, e.job.JobTarget, a.Owner, root, evidence)
	cancel()
	e.cleanupEvidencePending = err != nil
	a.recordError(e, "persist_cleanup_evidence", err)
}
