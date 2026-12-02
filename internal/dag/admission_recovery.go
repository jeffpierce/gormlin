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
	rec, err := s.recoverAdmissionsCounted(ctx, runID)
	rec.count(unit)
	if err != nil {
		rec.settle(unit, err)
		return err
	}
	if rec.committed() {
		unit.SetEffect(seam.EffectCommitted)
	} else {
		unit.SetOutcome(seam.UnitOutcomeNoop)
		unit.SetEffect(seam.EffectNone)
	}
	return nil
}

// recoverAdmissionsCounted is RecoverAdmissions reporting what it wrote before
// it returned (recoveryWrites), so a pass that fails later still says what
// recovery committed.
func (s *Store) recoverAdmissionsCounted(ctx context.Context, runID seam.OpaqueID) (rec recoveryWrites, err error) {
	ctx, flushNotifications := conversation.StateNotificationScope(ctx)
	defer flushNotifications()
	// A live owner will finish or leave the retained join for the next scan.
	// Never let a skipped recovery look like a completed reconciliation.
	release, err := s.tryRunAdmission(ctx, runID, true)
	if err != nil {
		return rec, err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer releaseAdmission(release, notices)
	run, err := s.admissionCopyRun(ctx, runID)
	if err != nil {
		return rec, err
	}
	if err = s.checkPreparedAdmissionRun(ctx, run); err != nil {
		return rec, err
	}
	// A stopped run's reserved attempt whose admission is over without a child has nothing to
	// recover or cancel: settle it so the run can end (admission_stop_settle.go).
	if changed, settleErr := s.settleStoppedUnadmitted(ctx, run); settleErr != nil {
		return rec, settleErr
	} else if changed {
		rec.runs++
		if run, err = s.admissionCopyRun(ctx, runID); err != nil {
			return rec, err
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
				rec.runs++
			}
			if err != nil {
				return rec, err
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
		return rec, nil
	}
	producer, _, err := s.OpenWorkProducer(ctx, s.lifetime, runID)
	if err != nil {
		return rec, err
	}
	for _, t := range run.Tasks {
		for _, a := range t.Attempts {
			if a.AdmissionPending == nil || a.Admission == nil {
				continue // none pending, or unverified: held above, only that task
			}
			settled := false
			if a.Admission != nil {
				wrote, err := s.conversations.RestoreRetainedChildOrigin(ctx, producer, *a.AdmissionPending, *a.Admission)
				rec.assignment(wrote)
				if err != nil {
					return rec, err
				}
				observation, err := s.effectiveAttempt(ctx, producer, run, t.ID, a.ID)
				if err != nil {
					return rec, err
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
				return rec, err
			}
			if wrote {
				rec.runs++
			}
			if a.QueuedRetryCommandID != "" || wrote {
				// This attempt's admission is settled on the run, so its held
				// process-local record is spent. Kept, it no longer matched the
				// attempt (AdmissionPending is cleared), and every later recovery
				// refused the whole run as admission_effect_unconfirmed: run
				// 1947018d stayed "running" after stop_run (gormlin_bugs:547).
				s.releasePreparedAdmission(ctx, runID, t.ID, a)
			}
			noteAdmissionRecovered(s.admissionLogger(ctx), run, a)
		}
	}
	return rec, nil
}
