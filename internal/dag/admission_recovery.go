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
func (s *Store) RecoverAdmissions(ctx context.Context, runID seam.OpaqueID) error {
	ctx, flushNotifications := conversation.StateNotificationScope(ctx)
	defer flushNotifications()
	// A live owner will finish or leave the retained join for the next scan.
	// Never let a skipped recovery look like a completed reconciliation.
	if err := tryTaskAdmission(ctx, &s.admit); err != nil {
		return err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer s.releaseAdmission(notices)
	run, err := s.admissionCopyRun(ctx, runID)
	if err != nil {
		return err
	}
	if err = s.checkPreparedAdmissionRun(ctx, run); err != nil {
		return err
	}
	// A stopped run's reserved attempt whose admission is over without a child has nothing to
	// recover or cancel: settle it so the run can end (admission_stop_settle.go).
	if changed, settleErr := s.settleStoppedUnadmitted(ctx, run); settleErr != nil {
		return settleErr
	} else if changed {
		if run, err = s.admissionCopyRun(ctx, runID); err != nil {
			return err
		}
	}
	pending, uncertain := false, false
	var preparedFailure string
	for _, task := range run.Tasks {
		for _, attempt := range task.Attempts {
			pending = pending || attempt.AdmissionPending != nil
			uncertain = uncertain || (attempt.AdmissionPending != nil && attempt.Admission == nil)
			if preparedFailure == "" && attempt.AdmissionPending != nil && attempt.Admission == nil {
				if summary, ok := s.preparedAdmissionEvidence(ctx, runID, task.ID, attempt.ID, attempt.AdmissionPending.CommandID); ok && summary.Failed {
					preparedFailure = preparedAdmissionDescription(summary)
				}
			}
		}
	}
	if !pending {
		return nil
	}
	if uncertain {
		if preparedFailure != "" {
			return held("child_prepared_agent_held", preparedFailure)
		}
		// Other writes replace this whole run, so even reconciling a sibling
		// attempt from this stale view could erase an unacknowledged Retain.
		// Other runs remain eligible for independent reconciliation.
		return held("child_admission_unknown", "A child admission may have been retained, but its exact identity cannot yet be verified. The original attempt remains pending for reconciliation.")
	}
	producer, _, err := s.OpenWorkProducer(ctx, s.lifetime, runID)
	if err != nil {
		return err
	}
	for _, t := range run.Tasks {
		for _, a := range t.Attempts {
			if a.AdmissionPending == nil {
				continue
			}
			settled := false
			if a.Admission != nil {
				if err := s.conversations.RestoreRetainedChildOrigin(ctx, producer, *a.AdmissionPending, *a.Admission); err != nil {
					return err
				}
				observation, err := s.effectiveAttempt(ctx, producer, run, t.ID, a.ID)
				if err != nil {
					return err
				}
				settled = observation.ResultID != "" && terminalAttempt(string(observation.Outcome))
			}
			if err := s.admissionMutate(ctx, runID, func(r *runDoc) error {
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
				r.appendLog("admission_recovered", string(task.ID), string(attempt.ID), "retained source preserved or exact cancellation queued; no replacement enrolled", "")
				refreshRunState(r)
				r.touch()
				return nil
			}); err != nil {
				return err
			}
			s.admissionLogger(ctx).Warn("DAG incomplete admission recovered", "module", "dag", "run_id", runID, "attempt_id", a.ID, "work_origin_id", a.WorkOriginID, "effect", "reservation settled or exact child cancellation queued")
		}
	}
	return nil
}
