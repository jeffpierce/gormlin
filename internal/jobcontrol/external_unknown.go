package jobcontrol

import (
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// externalOnly reports whether err says only that a container's completion could not be
// confirmed. A panic, an unresolved reader close or unknown group membership is a different
// problem and is not covered.
func externalOnly(err error) bool {
	return err != nil && errors.Is(err, seam.ErrJobProcessExternalOutcomeUnknown) &&
		!errors.Is(err, errOwnedProcessCallPanicked) &&
		!errors.Is(err, seam.ErrJobProcessReaderCloseUnconfirmed) &&
		!errors.Is(err, seam.ErrJobProcessMembershipUnknown)
}

// acceptExternalUnknown ends the hold an unconfirmed container completion put on an ended
// execution. The container runtime cannot be asked afterwards whether the stop finished, so
// waiting never produces an answer. It asks for the stop once more (the background check, which
// is harmless when the container is already gone), logs what came back, and lets the job settle
// with that cause recorded (jobs.Store.Settle writes it). Any other close failure stays held.
func (a *Authority) acceptExternalUnknown(e *execution) {
	if !e.externalUnconfirmed.Load() {
		return
	}
	started := time.Now()
	cause := ""
	if e.closeFailed.Load() {
		if !externalOnly(e.cleanupCloseErr) {
			return // another close failure is still unresolved; it keeps the hold
		}
		if e.process != nil {
			if err := closeOwned(e.process); err != nil {
				if !externalOnly(err) {
					retainCloseFailure(e, err)
					a.note(slog.LevelWarn, "container stop check failed; job stays held", "receipt", true, "job_id", e.job.JobID,
						"job_attempt_id", e.job.JobAttemptID, "cause", err.Error(), "effect", "the job is not settled until this is resolved")
					return
				}
				cause = err.Error()
			}
		}
		e.closeFailed.Store(false)
		e.cleanupCloseErr = nil
		e.cleanupUnobservable.Store(false)
	}
	e.externalUnconfirmed.Store(false)
	if e.pendingSettlement == nil {
		e.pendingSettlement = &seam.JobSettlement{Outcome: seam.JobInterrupted, ReasonCode: "owned_cleanup_recovered", NoProcessCreated: e.process == nil}
	}
	e.pendingSettlement.ExternalOutcomeUnconfirmed = true
	a.note(slog.LevelInfo, "container completion unconfirmed; settling the job", "receipt", true, "job_id", e.job.JobID,
		"job_attempt_id", e.job.JobAttemptID, "decision", "settle_with_cause", "stop_check_ms", time.Since(started).Milliseconds(),
		"cause", cause, "effect", "the job is recorded as ended with this cause; a leftover container may still be running")
}
