package dag

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecoverAdmissions settles incomplete retained joins, without enrolling or
// creating another child. It shares admission ownership with live creation.
// Run it before cancellation so a crash between attempt and origin writes
// cannot strand Stop behind a missing child assignment.
//
// It is one unit (dag.admission.recover) for callers that run it on its own,
// as the DAG controller does before Reconcile: what it saved or why it failed
// is on that event, since the Reconcile that follows (or never runs, after a
// failure) cannot see it. Reconcile's own recovery stage counts on its pass.
func (s *Store) RecoverAdmissions(ctx context.Context, runID seam.OpaqueID) (err error) {
	ctx, unit := startDAGUnit(ctx, s.log, unitAdmissionRecover)
	unit.Set("run_id", string(runID))
	defer unit.End(&err)
	saved, err := s.recoverAdmissionsCounted(ctx, runID)
	unit.Count("admissions_recovered", int64(saved))
	if err != nil {
		settlePass(unit, seam.PhaseReconciliation, saved > 0, err)
		return err
	}
	if saved > 0 {
		unit.SetEffect(seam.EffectCommitted)
	} else {
		unit.SetOutcome(seam.UnitOutcomeNoop)
		unit.SetEffect(seam.EffectNone)
	}
	return nil
}

// recoverAdmissionsCounted is RecoverAdmissions reporting how many run writes
// it saved before it returned, so a pass that fails later still says what
// recovery committed.
func (s *Store) recoverAdmissionsCounted(ctx context.Context, runID seam.OpaqueID) (saved int, err error) {
	ctx, flushNotifications := conversation.StateNotificationScope(ctx)
	defer flushNotifications()
	// A live owner will finish or leave the retained join for the next scan.
	// Never let a skipped recovery look like a completed reconciliation.
	release, err := s.tryRunAdmission(ctx, runID, true)
	if err != nil {
		return saved, err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer releaseAdmission(release, notices)
	run, err := s.admissionCopyRun(ctx, runID)
	if err != nil {
		return saved, err
	}
	if err = s.checkPreparedAdmissionRun(ctx, run); err != nil {
		return saved, err
	}
	// A stopped run's reserved attempt whose admission is over without a child has nothing to
	// recover or cancel: settle it so the run can end (admission_stop_settle.go).
	if changed, settleErr := s.settleStoppedUnadmitted(ctx, run); settleErr != nil {
		return saved, settleErr
	} else if changed {
		saved++
		if run, err = s.admissionCopyRun(ctx, runID); err != nil {
			return saved, err
		}
	}
	// An attempt whose child admission may have been retained but whose exact
	// identity cannot be verified stays pending, and its task is the only thing
	// held (no replacement child is started for it: the duplicate-child guard in
	// admission_action.go). The rest of the run is recovered and advanced: each
	// write below changes one attempt of a fresh copy of the run, so it cannot
	// replace the unverified attempt's record.
	for _, task := range run.Tasks {
		a := run.currentAttempt(task)
		if a != nil && a.QueuedRetryCommandID != "" && a.AdmissionPending != nil && a.Admission == nil {
			ok, err := s.recoverQueuedChild(ctx, runID, task.ID, a.ID)
			if ok {
				saved++
			}
			if err != nil {
				return saved, err
			}
		}
	}
	pending := false
	for _, task := range run.Tasks {
		for _, attempt := range task.Attempts {
			if attempt.QueuedRetryCommandID != "" && attempt.Admission == nil {
				continue // Exact queued recovery recorded its outcome above.
			}
			pending = pending || attempt.AdmissionPending != nil
			if attempt.AdmissionPending == nil || attempt.Admission != nil {
				unverifiedAdmissions.Delete(attempt.ID)
				continue
			}
			reason := "a child admission may have been retained, but its exact identity cannot yet be verified"
			if summary, ok := s.preparedAdmissionEvidence(ctx, runID, task.ID, attempt.ID, attempt.AdmissionPending.CommandID); ok && summary.Failed {
				reason = preparedAdmissionDescription(summary)
			}
			s.noteUnverifiedAdmission(runID, task.ID, attempt.ID, reason)
		}
	}
	if !pending {
		return saved, nil
	}
	producer, _, err := s.OpenWorkProducer(ctx, s.lifetime, runID)
	if err != nil {
		return saved, err
	}
	for _, t := range run.Tasks {
		for _, a := range t.Attempts {
			if a.AdmissionPending == nil || a.Admission == nil {
				continue // none pending, or unverified: held above, only that task
			}
			settled := false
			if a.Admission != nil {
				if err := s.conversations.RestoreRetainedChildOrigin(ctx, producer, *a.AdmissionPending, *a.Admission); err != nil {
					return saved, err
				}
				observation, err := s.effectiveAttempt(ctx, producer, run, t.ID, a.ID)
				if err != nil {
					return saved, err
				}
				settled = observation.ResultID != "" && terminalAttempt(string(observation.Outcome))
			}
			wrote := false
			if err := s.admissionMutate(ctx, runID, func(r *runDoc) error {
				wrote = false
				task, attempt := r.attempt(a.ID)
				if attempt == nil || attempt.AdmissionPending == nil {
					return errNoChange
				}
				if attempt.WorkOriginID != a.WorkOriginID || !reflect.DeepEqual(attempt.Admission, a.Admission) || !reflect.DeepEqual(attempt.AdmissionPending, a.AdmissionPending) {
					return errNoChange
				}
				attempt.AdmissionPending = nil
				attempt.AdmissionAborted = true
				if !settled {
					queueAttemptCancel(r, task, attempt)
				}
				row := r.appendLog("admission_recovered", string(task.ID), string(attempt.ID), "retained source preserved or exact cancellation queued; no replacement enrolled", "")
				if attempt.QueuedRetryCommandID != "" {
					row.CommandID, row.ReceiptID = string(attempt.QueuedRetryCommandID), string(attempt.ChildReceiptID)
				}
				refreshRunState(r)
				r.touch()
				wrote = true
				return nil
			}); err != nil {
				return saved, err
			}
			if wrote {
				saved++
			}
			if a.QueuedRetryCommandID != "" {
				s.releasePreparedAdmission(ctx, runID, t.ID, a)
			}
			s.admissionLogger(ctx).Warn("DAG incomplete admission recovered", "module", "dag", "run_id", runID, "attempt_id", a.ID, "work_origin_id", a.WorkOriginID, "effect", "reservation settled or exact child cancellation queued")
		}
	}
	return saved, nil
}
