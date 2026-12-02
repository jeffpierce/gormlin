package jobcontrol

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// This optional native Windows proof is stronger than a nonempty survivor
// list: the owned members ended, an escapee missed the cancellation bound,
// and every local output callback returned. The entire tree did not end.
type escapedCancellationOwner interface {
	EscapedCancellationObserved() bool
	ReleaseEscapedCancellationHandles() error
}

func (a *Authority) finishEscapedCancellation(e *execution, exit seam.JobProcessExit, waitErr error) bool {
	owner, ok := e.process.(escapedCancellationOwner)
	if !ok || !owner.EscapedCancellationObserved() || !exit.RootExited || exit.GroupEmpty || len(exit.EscapedSurvived) == 0 {
		return false
	}
	e.escapedCancel = true
	evidence := escapedCancellationSettlement(exit)
	// The native owner already reported the survivor and any independent drain failure.
	if waitErr != nil {
		evidence.Cause += " Output drain was not completed."
	}
	e.pendingSettlement = &evidence
	e.outputPending = e.capture != nil
	ctx, cancel := durableContext()
	defer cancel()
	if err := a.commitEscapedCancellation(ctx, e); err != nil {
		a.recordProcessError(e, "settle_escaped_cancellation", err)
	}
	return true
}

func escapedCancellationSettlement(exit seam.JobProcessExit) seam.JobSettlement {
	return seam.JobSettlement{Outcome: seam.JobInterrupted,
		ReasonCode: seam.JobReasonEscapedSurvivor,
		Cause:      "Cancellation could not end escaped descendants: " + strings.Join(exit.EscapedSurvived, ", ") + ". Process-group exit is unconfirmed; launch resources are retained.",
		Exit:       &exit}
}

// An absent native Windows job object says nothing about the survivor. A
// previous owner that died before settlement may have saved its named witness.
func (a *Authority) recoverEscapedCancellation(ctx context.Context, job seam.JobRecord) (seam.JobRecord, error) {
	if !job.Exit.RootExited || (!job.CancelRequested && !job.ShutdownRequested) {
		return seam.JobRecord{}, fmt.Errorf("escaped descendants remain unconfirmed: %s", strings.Join(job.Exit.EscapedSurvived, ", "))
	}
	if _, err := a.OutputStore.Inspect(ctx, job.JobTarget); err == nil {
		if job.Output == nil || !job.Output.Closed {
			if _, err := a.OutputStore.Abandon(ctx, job.JobTarget); err != nil {
				return seam.JobRecord{}, err
			}
		}
	} else if errorCode(err) != seam.CodeJobMissing {
		return seam.JobRecord{}, err
	}
	evidence := escapedCancellationSettlement(*job.Exit)
	if job.Cause != "" {
		evidence.Cause = job.Cause
	}
	return a.Store.Settle(ctx, job.JobTarget, job.Owner, evidence)
}

// Commit without releaseLaunch. Learn the exact native effect once, keep its
// witness durable before dropping observer handles, and retry only host effects
// still pending. Neither observer release nor settlement frees launch files.
func (a *Authority) commitEscapedCancellation(ctx context.Context, e *execution) error {
	e.awaitCancelRecord()
	if !e.escapedWitnessSaved {
		recorder, ok := a.Store.(seam.JobCleanupRecorder)
		if !ok {
			return fmt.Errorf("escaped cancellation evidence recorder unavailable")
		}
		root := e.process.Identity()
		if _, err := recorder.RecordCleanup(ctx, e.job.JobTarget, a.Owner, &root, *e.pendingSettlement); err != nil {
			return fmt.Errorf("persist escaped cancellation witness: %w", err)
		}
		e.escapedWitnessSaved = true
		e.cleanupEvidencePending = false
	}
	if e.outputPending {
		if _, err := e.capture.Finish(ctx, e.pendingSettlement.Exit.OutputDrainComplete); err != nil {
			return fmt.Errorf("finalize escaped cancellation output: %w", err)
		}
		e.outputPending = false
	}
	if !e.escapedHandlesReleased {
		if err := e.process.(escapedCancellationOwner).ReleaseEscapedCancellationHandles(); err != nil {
			return fmt.Errorf("release escaped cancellation observer handles: %w", err)
		}
		e.escapedHandlesReleased = true
	}
	job, err := a.Store.Settle(ctx, e.job.JobTarget, a.Owner, *e.pendingSettlement)
	if err != nil {
		return fmt.Errorf("persist escaped cancellation: %w", err)
	}
	e.holdRelease.Store(false)
	e.pendingSettlement = nil
	a.finishActions(job)
	a.observeTerminal(job, a.endsInForeground(e))
	return nil
}
