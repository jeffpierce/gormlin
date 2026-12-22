package jobcontrol

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"runtime"
	"time"
)

// Later cleanup can strengthen process proof, never rewrite already-published
// output coverage or the observed exit status (including a nonzero status).
func mergeCleanupEvidence(prior *seam.JobProcessExit, next seam.JobProcessExit) seam.JobProcessExit {
	if prior == nil {
		return next
	}
	next.RootExited = next.RootExited || prior.RootExited
	next.GroupEmpty = next.GroupEmpty || prior.GroupEmpty
	next.OutputDrainComplete = prior.OutputDrainComplete
	if prior.RootExitCode != nil {
		code := *prior.RootExitCode
		next.RootExitCode = &code
	}
	if next.Notice == "" {
		next.Notice = prior.Notice
	}
	return next
}

// Persist created-but-not-running evidence before a deliberate cleanup request.
// A failed identity read is retained as uncertainty, never a no-process claim.
func (a *Authority) persistCreatedFailure(e *execution, cause error) {
	e.pendingSettlement = &seam.JobSettlement{Outcome: seam.JobInterrupted,
		ReasonCode: "launch_evidence_incomplete", Cause: cause.Error(),
		ExternalOutcomeUnconfirmed: errors.Is(cause, seam.ErrJobProcessExternalOutcomeUnknown) || seam.JobUsesContainer(e.job)}
	e.externalUnconfirmed.Store(e.pendingSettlement.ExternalOutcomeUnconfirmed)
	if e.pendingSettlement.ExternalOutcomeUnconfirmed {
		e.cleanupUnobservable.Store(true)
	}
	recorder, ok := a.Store.(seam.JobCleanupRecorder)
	if !ok {
		e.cleanupEvidencePending = true
		a.Logger.Warn("created process evidence persistence unavailable", "job_id", e.job.JobID,
			"effect", "owned process retained; restart identity may be unknown")
		return
	}
	var root *seam.HostProcessIdentity
	id := e.process.Identity()
	if id.MachineID != "" && id.PID != 0 && id.CreationToken != "" {
		root = &id
	}
	ctx, cancel := durableContext()
	_, err := recorder.RecordCleanup(ctx, e.job.JobTarget, a.Owner, root, *e.pendingSettlement)
	cancel()
	e.cleanupEvidencePending = err != nil && (root != nil || e.pendingSettlement.ExternalOutcomeUnconfirmed)
	a.recordError(e, "persist_created_process_failure", err)
}

// Preserve the prior qualified Unix fallback only for an actual native adapter
// without newer owned-handle observation. Container decorators and Windows
// owners never gain numeric-process authority from a missing optional method.
func (a *Authority) observeOwnedCleanup(ctx context.Context, process seam.JobProcess) (seam.JobProcessExit, error) {
	exit, err := seam.ObserveJobCleanup(ctx, process)
	if _, ok := process.(seam.JobProcessCleanupObserver); ok {
		return exit, err
	}
	native, ok := process.(seam.JobNativeGroupRecovery)
	if !ok || runtime.GOOS == "windows" || a.KillOrphan == nil || (exit.RootExited && exit.GroupEmpty) {
		return exit, err
	}
	id := native.NativeProcessGroupRecoveryIdentity()
	if id != process.Identity() {
		return exit, errors.New("native group recovery identity mismatch")
	}
	if _, recoveryErr := a.KillOrphan(ctx, id); recoveryErr != nil {
		return exit, errors.Join(err, recoveryErr)
	}
	// The pre-existing adapter checks root incarnation and qualified PGID
	// absence. Keep code/output facts; never synthesize a zero exit status.
	exit.RootExited, exit.GroupEmpty, exit.ObservedAt = true, true, time.Now().UTC()
	return exit, nil
}
