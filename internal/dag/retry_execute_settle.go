package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func queuedRetryProjection(t *taskDoc) (string, string) {
	switch {
	case t.QueuedRetry != nil && t.QueuedRetry.Blocked != "":
		return "held", t.QueuedRetry.Blocked
	case t.QueuedRetry != nil:
		return "pending", reasonRetryQueued
	case t.Reason == reasonRetryChildUnconfirmed:
		return "held", t.Reason
	case t.RetryFailure != "":
		return t.State, t.RetryFailure
	case mergeAdmissionWaiting(t):
		return "pending", t.Reason
	default:
		return t.State, t.Reason
	}
}

// A refusal before reservation can leave the source intact. After reservation,
// only a known unentered child can be settled as failed or cancelled; other
// outcomes belong to exact admission recovery and cancellation.
func (s *Store) settleQueuedRetry(ctx context.Context, e *queuedExecution, cause error) error {
	if priorRunWriteUnconfirmed(cause) {
		e.log(ctx, s, "write_unconfirmed", queuedRetryCause(cause))
		return nil
	}
	reason := queuedRetryCause(cause)
	stage := ""
	var released *attemptDoc
	err := s.admissionMutate(ctx, e.key.RunID, func(r *runDoc) error {
		t := r.task(e.key.TaskID)
		if t == nil {
			return errNoChange
		}
		if q := t.QueuedRetry; q != nil && *q == e.queued {
			if q.GitStarted && !e.gitCleaned {
				q.Blocked = reasonRetryGitUnconfirmed
				e.appendLog(r, "retry_queue_held", q.Blocked+": "+reason, seam.OutcomeHeld)
				stage = "worktree_held"
			} else {
				clearQueuedRetry(r, t)
				t.RetryFailure = reason
				if t.waitingToRetry() {
					t.Retry.Waiting, t.Retry.NextAt = false, ""
					t.State = "failed"
				}
				e.appendLog(r, "retry_queue_failed", reason, seam.OutcomeFailed)
				stage = "refused"
			}
			refreshRunState(r)
			r.touch()
			return nil
		}
		a := r.currentAttempt(t)
		if a == nil || a.ID != e.queued.AttemptID || a.QueuedRetryCommandID != e.key.CommandID || a.AdmissionPending == nil {
			return errNoChange
		}
		if a.Admission != nil {
			t.Reason, a.Reason = "retry_child_recovery: "+reason, "retry_child_recovery: "+reason
			e.appendLog(r, "retry_child_admission_failed", reason, "")
			stage = "retained_child_recovery"
			r.touch()
			return nil
		}
		if s.queuedEnrollmentFenced(e) && !a.RetryChildEntered {
			a.CancelRequested = true
		}
		released = settleQueuedChild(r, t, a, reason, e.knownNoChild)
		stage = "child_refused"
		if released == nil {
			stage = "child_held"
		}
		return nil
	})
	if err == nil && stage != "" {
		if released != nil {
			s.releasePreparedAdmission(ctx, e.key.RunID, e.key.TaskID, released.ID, released.AdmissionPending.CommandID)
		}
		e.log(ctx, s, stage, reason)
	}
	return err
}

func settleQueuedChild(r *runDoc, t *taskDoc, a *attemptDoc, cause string, knownNoChild bool) *attemptDoc {
	var original *attemptDoc
	event, outcome := "retry_child_held", seam.OutcomeHeld
	if a.WorkOriginID != "" || (a.RetryChildEntered && !knownNoChild) {
		a.Reason, t.Reason = reasonRetryChildUnconfirmed, reasonRetryChildUnconfirmed
	} else {
		copy := *a
		original = &copy
		event, outcome = "retry_child_not_started", seam.OutcomeFailed
		if r.StopRequested || a.CancelRequested {
			outcome = seam.OutcomeCancelled
		}
		a.State, a.Reason, a.AdmissionPending, a.AdmissionAborted = string(outcome), cause, nil, true
		t.State, t.Reason = a.State, cause
	}
	row := r.appendLog(event, string(t.ID), string(a.ID), cause, outcome)
	row.CommandID, row.ReceiptID = string(a.QueuedRetryCommandID), string(seam.NewOpaqueID())
	refreshRunState(r)
	r.touch()
	return original
}

// The reservation precedes a durable checkpoint for entering child creation.
// Recovery may settle an unentered child. An entered child without its
// retained assignment stays held with the exact command and worktree.
func (s *Store) recoverQueuedChild(ctx context.Context, runID, taskID, attemptID seam.OpaqueID) (saved bool, err error) {
	var released *attemptDoc
	var commandID, childCommandID seam.OpaqueID
	var cause string
	err = s.admissionMutate(ctx, runID, func(r *runDoc) error {
		t, a := r.attempt(attemptID)
		if t == nil || t.ID != taskID || t.Current != attemptID || a.AdmissionPending == nil ||
			a.Admission != nil || a.QueuedRetryCommandID == "" || a.Reason == reasonRetryChildUnconfirmed {
			return errNoChange
		}
		commandID, childCommandID = a.QueuedRetryCommandID, a.AdmissionPending.CommandID
		cause = "retry_interrupted_before_child"
		if a.RetryChildEntered || a.WorkOriginID != "" {
			cause = reasonRetryChildUnconfirmed
		}
		released = settleQueuedChild(r, t, a, cause, false)
		return nil
	})
	if err == nil && commandID != "" {
		if released != nil {
			s.releasePreparedAdmission(ctx, runID, taskID, released.ID, released.AdmissionPending.CommandID)
		}
		s.admissionLogger(ctx).Info("DAG queued retry child recovered", "module", "dag", "run_id", runID, "task_id", taskID,
			"command_id", commandID, "attempt_id", attemptID, "child_command_id", childCommandID, "cause", cause)
	}
	return err == nil && commandID != "", err
}
