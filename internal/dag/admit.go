package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// admitTask admits one task's child and records the new attempt. Admission
// owns this run, so the DAG state the plan computed is still true
// when the child is created. The conversation store observes the live parent
// after provisioning, while the reservation keeps the original command.
// A retry replaces the task's current attempt.
func (s *Store) admitTask(ctx context.Context, producer *conversation.WorkProducer, runID, taskID seam.OpaqueID, retry bool) (seam.DAGAttemptSnapshot, error) {
	ctx, flushNotifications := conversation.StateNotificationScope(ctx)
	defer flushNotifications()
	release, err := s.tryRunAdmission(ctx, runID, true)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer releaseAdmission(release, notices)
	return s.admitTaskLocked(ctx, producer, runID, taskID, retry)
}

// Caller owns admission for runID, including source qualification for retry.
func (s *Store) admitTaskLocked(ctx context.Context, producer *conversation.WorkProducer, runID, taskID seam.OpaqueID, retry bool, proof ...*seam.DAGNativeAbandonRetryReceipt) (seam.DAGAttemptSnapshot, error) {
	run, err := s.admissionCopyRun(ctx, runID)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	plan, err := s.planTaskAdmission(ctx, producer, run, taskID, retry)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	plan, err = detachAdmissionPlan(plan)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	retainedPlan, err := detachAdmissionPlan(plan)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	var retainedNative *seam.DAGNativeAbandonRetryReceipt
	if len(proof) > 0 {
		retainedNative, err = cloneNativeRetryReceipt(proof[0])
		if err != nil {
			return seam.DAGAttemptSnapshot{}, err
		}
	}
	action, err := s.beginPreparedAdmission(ctx, runID, taskID, plan.Command.Upstream.AttemptID, plan.Command.CommandID)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	defer action.finish()
	queued := queuedExecutionFrom(ctx)
	task := run.task(taskID)
	wt, err := s.provisionWorktree(ctx, run, task, plan.Ordinal, action)
	if err != nil {
		if !retry && task.MergeConflict != nil && task.MergeConflict.Resolution != nil && replaceableMergeInputs(err) {
			return seam.DAGAttemptSnapshot{}, s.supersedeForAdmission(ctx, run, task, err)
		}
		var conflict *mergeConflictRefusal
		if errors.As(err, &conflict) {
			if saveErr := s.retainMergeConflict(ctx, runID, taskID, conflict); saveErr != nil {
				return seam.DAGAttemptSnapshot{}, &mergeConflictRefusal{error: saveErr}
			}
		}
		var notMade worktreeNotMade
		if queued != nil || errors.As(err, &notMade) {
			// Durable evidence covers a queued Git action. A first start whose
			// worktree was not made has no child and no attempt; a later start
			// takes another worktree name, so nothing of this one is reused.
			action.handoffComplete()
		} else if priorRunWriteUnconfirmed(err) {
			action.beginReservation()
		}
		return seam.DAGAttemptSnapshot{}, err
	}
	plan.Command.OperatorGrant, err = taskOperatorGrant(run, wt)
	if err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	retainedPlan.Command.OperatorGrant = plan.Command.OperatorGrant.Clone()
	prepared, err := s.conversations.PrepareChildAdmission(ctx, plan.Command)
	if err != nil {
		if queued == nil {
			s.childRefused(ctx, run, taskID, plan, wt, err)
		} else {
			err = s.cleanupQueuedWorktree(ctx, queued, action, run, wt, err)
		}
		return seam.DAGAttemptSnapshot{}, err
	}
	// A ref can move while Git creates the worktree or while the child is
	// prepared. Check again before reserving an attempt; the unused worktree
	// goes through the existing prepared-action cleanup and recovery path.
	if c := task.MergeConflict; c != nil && c.Resolution != nil {
		if err = s.verifyResolvedAdmissionInputs(ctx, run, task, wt, action); err != nil {
			return seam.DAGAttemptSnapshot{}, err
		}
	}
	if queued != nil {
		if err := s.recheckQueuedSourceChild(ctx, queued); err != nil {
			return seam.DAGAttemptSnapshot{}, s.cleanupQueuedWorktree(ctx, queued, action, run, wt, err)
		}
	}
	if err := s.recheckNativeRecoveryRetry(ctx, run, task, retainedNative, wt); err != nil {
		return seam.DAGAttemptSnapshot{}, err
	}
	attemptID := plan.Command.Upstream.AttemptID
	expected := task.Current
	var retainedWorktree *worktreeDoc
	if wt != nil {
		value := *wt
		retainedWorktree = &value
	}
	// Reserve the attempt and worktree before child creation. A failed or
	// uncertain child/owner write can never return this task to automatic retry.
	action.beginReservation()
	err = s.admissionMutate(ctx, runID, func(r *runDoc) error {
		t := r.task(taskID)
		if t == nil || t.Current != expected || (!retry && t.State != "ready" && t.State != "held") {
			return held("active_attempt", "The DAG task changed before admission.")
		}
		if queued != nil {
			if err := s.qualifyQueuedReservation(r, queued); err != nil {
				return err
			}
		} else if t.QueuedRetry != nil {
			return held("retry_already_queued", "This task has a queued public Retry.")
		}
		if autoRetryFrom(ctx) && !t.waitingToRetry() {
			return held("retry_wait_ended", "The automatic retry wait ended before reservation.")
		}
		if err := reopenAtAdmission(ctx, r, taskID); err != nil {
			return err
		}
		if c := task.MergeConflict; c != nil && c.Resolution != nil {
			current, err := currentMergeConflict(r, MergeConflictKey{RunID: runID, TaskID: taskID, HoldID: c.ID})
			if err != nil {
				return err
			}
			if current.MergeConflict.Resolution == nil || current.MergeConflict.Resolution.ID != c.Resolution.ID || !c.matchesRunInputs(r, current) {
				return held("merge_conflict_inputs_changed", "The resolution or DAG predecessor attempts changed before admission.")
			}
		}
		added := retainedAdmissionAttempt(attemptID, retainedPlan, retainedWorktree)
		if len(proof) > 0 {
			added.NativeRetry = retainedNative
			r.appendLog("retry_source_retained", string(taskID), string(attemptID), string(expected), "")
		}
		if queued != nil {
			recordQueuedReservation(r, t, added, queued)
		}
		t.Attempts = append(t.Attempts, added)
		recordEscalation(r, t, added, retainedPlan)
		t.Current, t.State, t.Reason, t.MergeConflict = attemptID, "pending", "admission_incomplete", nil
		t.RetryFailure = ""
		noteTransientRetryStart(ctx, r, t, attemptID)
		r.State = "running"
		r.touch()
		r.appendLog("attempt_reserved", string(taskID), string(attemptID), "", "")
		for _, note := range plan.PoolNotes {
			r.appendLog("pool_fallback", string(taskID), string(attemptID), note, "")
		}
		return nil
	})
	if err != nil {
		if queued != nil {
			return seam.DAGAttemptSnapshot{}, s.failQueuedReservation(ctx, queued, action, run, wt, err)
		}
		if disposition, ok := err.(*runWriteDispositionError); ok && disposition.RunID == runID && !disposition.AttemptedHere && !priorRunWriteUnconfirmed(disposition.Cause) {
			action.noReservation()
		}
		if s.failedReservationWorktree(ctx, run, taskID, attemptID, wt, err) && task.MergeConflict != nil {
			action.handoffComplete()
		}
		return seam.DAGAttemptSnapshot{}, err
	}
	noteAdmission(ctx, admissionReserved)
	if queued != nil {
		queued.log(ctx, s, "reserved", "")
		if err := s.enterQueuedChild(ctx, queued); err != nil {
			return seam.DAGAttemptSnapshot{}, err
		}
	}
	activated := false
	owner := conversation.ChildAdmissionOwner{
		Workspace: taskWorkspace(run, wt), AgentFailureSelection: &action.selection,
		Retain: func(child seam.ChildAdmission) error {
			return s.retainNoted(ctx, runID, taskID, attemptID, child)
		},
		Activate: func(publish func() error) error {
			if queued != nil {
				err := s.activateQueuedChild(ctx, queued, publish)
				activated = err == nil
				return err
			}
			if err := lockAdmission(ctx, &s.activation); err != nil {
				return err
			}
			defer s.activation.Unlock()
			if err := s.admissionRead(ctx, runID, func(r *runDoc) error {
				t, a := r.attempt(attemptID)
				if r.StopRequested || t == nil || t.Current != attemptID || a.CancelRequested {
					return held("admission_stopped", "The retained child was stopped before executable enrollment.")
				}
				return nil
			}); err != nil {
				return err
			}
			return publish()
		},
	}
	action.enter()
	child, err := s.conversations.AdmitOwnedSelectionPreparedChild(ctx, producer, prepared, plan.ParentBinding, plan.ParentRouteModel, owner)
	if err == nil && queued != nil && !activated {
		err = held("retry_enrollment_unconfirmed", "The child returned without confirming executable enrollment.")
	}
	action.returnedFromChild(err)
	noteAdmittedChild(ctx, child.WorkOriginID, err)
	if err != nil {
		if queued != nil && child.WorkOriginID == "" {
			_, queued.knownNoChild = action.selection.Snapshot()
		}
		// Once a child identity exists the worktree is retained too. Recovery uses
		// this exact assignment and cancels it; it never blindly creates a sibling.
		s.noteAdmissionIncomplete(ctx, runID, taskID, attemptID, child.WorkOriginID, err)
		return seam.DAGAttemptSnapshot{}, err
	}
	stamp := now()
	if err = s.admissionMutate(ctx, runID, func(r *runDoc) error {
		_, a := r.attempt(attemptID)
		if a == nil {
			return invalid("attempt_missing", "The admitted attempt is missing.")
		}
		a.AdmissionPending = nil
		a.Reason = ""
		a.AdmittedAt = stamp
		if queued != nil {
			row := r.appendLog("retry_enrolled", string(taskID), string(attemptID), "", "")
			row.CommandID, row.ReceiptID = string(queued.key.CommandID), string(child.ReceiptID)
		}
		if t := r.task(taskID); t != nil && t.Reason == "admission_incomplete" {
			t.Reason = ""
		}
		entry := r.appendLog("attempt_admitted", string(taskID), string(attemptID), "", "")
		if c := task.MergeConflict; c != nil && c.Resolution != nil {
			entry.ReceiptID = string(c.Resolution.ID)
			entry.Reason = "merge_hold_id=" + c.ID + " start_commit=" + c.Resolution.Start
		} else if !retry && task.LastMergeRefreshID != "" && len(task.Attempts) == 0 {
			entry.ReceiptID = string(task.LastMergeRefreshID)
		}
		r.touch()
		return nil
	}); err != nil {
		if queued != nil {
			action.handoffComplete() // The owner already confirmed the exact child.
		}
		return seam.DAGAttemptSnapshot{}, err
	}
	action.handoffComplete()
	if queued != nil {
		queued.log(ctx, s, "enrolled", "")
	}
	s.armDispatchStall(runID, attemptID, parseTime(stamp))
	s.admissionLogger(ctx).Info("DAG attempt admitted", "module", "dag", "run_id", runID, "task_id", taskID, "attempt_id", attemptID, "ordinal", plan.Ordinal, "retry", retry, "config_revision", plan.Command.ExpectedConfigRevision)
	return seam.DAGAttemptSnapshot{AttemptID: attemptID, Ordinal: plan.Ordinal, State: "pending", WorkOriginID: child.WorkOriginID,
		Child: child.Child, ChildReceiptID: child.ReceiptID, ConfigRevision: plan.Command.ExpectedConfigRevision, OperationID: "",
		CreatedAt: child.CreatedAt, Dependencies: append([]seam.DAGDependencyRef(nil), plan.Dependencies...)}, nil
}

func (s *Store) dependencyInputs(ctx context.Context, p *conversation.WorkProducer, run *runDoc, task *taskDoc) ([]seam.DAGDependencyRef, error) {
	out := []seam.DAGDependencyRef{}
	parents := map[seam.OpaqueID]bool{}
	for _, e := range run.Edges {
		if e.Child != task.ID || parents[e.Parent] {
			continue
		}
		parents[e.Parent] = true
		pt := run.task(e.Parent)
		pa := run.currentAttempt(pt)
		if pa == nil || pa.State != "completed" {
			return nil, held("dependency_pending", "DAG dependencies are not all successfully settled")
		}
		best, err := s.effectiveAttempt(ctx, p, run, pt.ID, pa.ID)
		if err != nil {
			return nil, err
		}
		if best.ResultID == "" || best.Outcome != seam.OutcomeCompleted {
			return nil, held("dependency_outcome", "A dependency has no successful qualified result")
		}
		out = append(out, seam.DAGDependencyRef{TaskID: pt.ID, AttemptID: pa.ID, ResultID: best.ResultID, ReceiptID: best.ReceiptID})
	}
	sortDeps(out)
	return out, nil
}

func sortDeps(d []seam.DAGDependencyRef) {
	for i := 1; i < len(d); i++ {
		for j := i; j > 0 && d[j].TaskID < d[j-1].TaskID; j-- {
			d[j], d[j-1] = d[j-1], d[j]
		}
	}
}
