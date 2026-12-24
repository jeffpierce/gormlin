package dag

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ControlDAG(ctx context.Context, cmd seam.DAGTaskCommand) (seam.DAGMutation, error) {
	return s.controlDAGReplay(ctx, cmd)
}

// validateControlStatic checks the command's shape. A control names the run
// and, for a task, the task: it acts on the task's current attempt, so an
// expected attempt id is only an optional hint (controlTarget).
func validateControlStatic(cmd seam.DAGTaskCommand) (err error) {
	if cmd.Action != "cancel" && cmd.Action != "retry" && cmd.Action != "stop_run" && !isReviewHoldAction(cmd.Action) {
		return invalid("action", "DAG control action is unsupported")
	}
	ids := []seam.OpaqueID{cmd.CommandID, cmd.RunID}
	if cmd.Action != "stop_run" {
		ids = append(ids, cmd.TaskID)
	}
	for _, id := range ids {
		if strings.TrimSpace(string(id)) == "" || len(id) > 512 {
			return invalid("identity", "DAG control identity is incomplete or oversized")
		}
	}
	if len(cmd.ExpectedAttemptID) > 512 {
		return invalid("identity", "DAG control identity is incomplete or oversized")
	}
	if cmd.Recovery != nil {
		if err = qualifyRecoveryCommand(cmd); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) controlDAGCurrent(ctx context.Context, cmd seam.DAGTaskCommand) (out seam.DAGMutation, err error) {
	if err = validateControlStatic(cmd); err != nil {
		return out, err
	}
	if cmd.Recovery != nil {
		if _, recoveryErr := s.validateRecovery(ctx, *cmd.Recovery, true); recoveryErr != nil {
			return out, recoveryErr
		}
	}
	if cmd.RetainedReviewRuling() && (cmd.Action != seam.DAGActionRetryAt || cmd.RetryChoice == "pinned" || cmd.RetryChoice == "rerun" || s.savedReviewPools != nil) {
		ctx = context.WithValue(ctx, retainedReviewRulingKey{}, cmd.RunID)
	}
	if err = s.qualifyControlTarget(ctx, cmd); err != nil {
		return out, err
	}
	defer func() {
		if err != nil {
			s.log.Info("DAG control refused", "module", "dag", "receipt", true, "run_id", cmd.RunID, "task_id", cmd.TaskID, "action", cmd.Action, "command_id", cmd.CommandID, "cause", diagnosticCause(err))
		}
	}()

	if isReviewHoldAction(cmd.Action) {
		return s.reviewHoldControl(ctx, cmd)
	}
	return s.retryAttempt(ctx, cmd)
}

// controlTarget finds the task a control names and its current attempt. The
// control acts on the attempt that is current now; an expected attempt id from
// a caller that read status a moment ago is only a hint, so a mismatch is one
// INFO line and the control carries on with the current attempt.
func (s *Store) controlTarget(r *runDoc, cmd seam.DAGTaskCommand) (*taskDoc, *attemptDoc, error) {
	t := r.task(cmd.TaskID)
	if t == nil {
		return nil, nil, invalid("task_missing", "The DAG task does not exist.")
	}
	a := r.currentAttempt(t)
	if a == nil {
		return nil, nil, invalid("attempt_missing", "That task has no attempt yet, so there is nothing to act on.")
	}
	if cmd.ExpectedAttemptID != "" && cmd.ExpectedAttemptID != t.Current {
		s.log.Info("DAG control resolved current attempt", "module", "dag", "receipt", true, "run_id", cmd.RunID, "task_id", cmd.TaskID, "action", cmd.Action, "command_id", cmd.CommandID,
			"expected_attempt_id", cmd.ExpectedAttemptID, "current_attempt_id", t.Current, "effect", "acted on the current attempt")
	}
	return t, a, nil
}

func (s *Store) recordCancel(decision StopDecision) (seam.DAGMutation, error) {
	cmd, pinned := decision.command, decision.attempt
	var notices []func()
	defer s.flushControlNotices(&notices)
	out := seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), RunID: cmd.RunID, TaskID: cmd.TaskID, Disposition: "cancel_requested"}
	err := s.mutateRunWait(cmd.RunID, true, controlFence(cmd), func(r *runDoc) error {
		if cmd.Endpoint.PrincipalID != "" {
			if err := qualifyRunPrincipal(r.Principal, cmd.Endpoint.PrincipalID); err != nil {
				return err
			}
		}
		task := r.task(cmd.TaskID)
		if task != nil && task.QueuedRetry != nil {
			q := task.QueuedRetry
			if q.CommandID == decision.queuedCommand && q.AttemptID == pinned {
				discardQueuedRetry(r, task, cmd.CommandID, out.ReceiptID, "task_cancelled")
				if task.waitingToRetry() {
					cancelTransientWait(r, task, r.currentAttempt(task))
				} else {
					refreshRunState(r)
					r.touch()
				}
				out.AttemptID, out.Disposition = pinned, "cancelled"
				return nil
			}
		}
		if pinned != "" && (task == nil || task.Current != pinned || task.QueuedRetry != nil) {
			out.AttemptID, out.Disposition = pinned, "already_terminal"
			notices = append(notices, func() {
				s.log.Info("DAG cancel kept its original attempt", "module", "dag", "receipt", true, "run_id", cmd.RunID,
					"task_id", cmd.TaskID, "attempt_id", pinned, "command_id", cmd.CommandID, "cause", "attempt_superseded")
			})
			return errNoChange
		}
		if pinned == "" && neverStartedTask(task) {
			cause := "operator_cancelled_before_start"
			dependency := terminalDependency(r, task)
			if dependency != nil {
				cause = "operator_cancelled_blocked_dependency"
			}
			task.State, task.Reason = "cancelled", cause
			task.MergeConflict = nil
			task.endWorktreeHold()
			r.appendLog("task_cancelled", string(task.ID), "", cause, "")
			refreshRunState(r)
			r.touch()
			out.Disposition = "cancelled"
			notices = append(notices, func() {
				attrs := []any{"module", "dag", "receipt", true, "run_id", cmd.RunID, "task_id", cmd.TaskID,
					"cause", cause, "command_id", cmd.CommandID}
				if dependency != nil {
					attrs = append(attrs, "dependency_task_id", dependency.ID, "dependency_state", dependency.State)
				}
				s.log.Info("DAG pending task cancelled", attrs...)
			})
			return nil
		}
		t, a, err := s.controlTarget(r, cmd)
		if err != nil {
			return err
		}
		out.AttemptID = a.ID
		if heldForWorktree(t) {
			// The attempt a review ordered never started; the current one is over.
			t.State, t.Reason, t.Pending = "cancelled", reasonCancelledWhileHeld, nil
			t.endWorktreeHold()
			r.appendLog("task_cancelled", string(t.ID), string(a.ID), reasonCancelledWhileHeld, "")
			refreshRunState(r)
			r.touch()
			out.Disposition = "cancelled"
			return nil
		}
		if t.waitingToRetry() {
			// The attempt already failed and the host is only waiting to start another: the cancel ends the wait.
			cancelTransientWait(r, t, a)
			out.Disposition = "cancelled"
			return nil
		}
		if a.State == "completed" || a.State == "failed" || a.State == "cancelled" {
			out.Disposition = "already_terminal"
			return errNoChange
		}
		if settled, err := cancelHeldTask(r, t, a); settled {
			if err != nil {
				out.Disposition = "already_terminal"
				return errNoChange
			}
			out.Disposition = "cancelled"
			return nil
		}
		if a.CancelRequested {
			out.Disposition = "already_cancelling"
			return errNoChange
		}
		a.CancelRequested = true
		if a.WorkOriginID != "" {
			r.Cancels = append(r.Cancels, &cancelDoc{CommandID: cmd.CommandID, TaskID: cmd.TaskID, AttemptID: a.ID, WorkOriginID: a.WorkOriginID, CreatedAt: now()})
		}
		r.appendLog("cancel_requested", string(cmd.TaskID), string(a.ID), "", "")
		r.touch()
		return nil
	}, &notices)
	out.Revision = s.catalogRevision()
	if err == nil {
		disposition, attempt := out.Disposition, out.AttemptID
		notices = append(notices, func() {
			s.log.Info("DAG cancel requested", "module", "dag", "receipt", true, "run_id", cmd.RunID, "task_id", cmd.TaskID, "attempt_id", attempt, "command_id", cmd.CommandID, "disposition", disposition, "queued_command_id", decision.queuedCommand)
		})
	} else {
		cause := diagnosticCause(err)
		notices = append(notices, func() {
			s.log.Warn("DAG cancel not recorded", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "command_id", cmd.CommandID, "cause", cause,
				"effect", "the live attempt was already asked to stop; the saved record can be repeated")
		})
	}
	return out, err
}

func (s *Store) retryAttempt(ctx context.Context, cmd seam.DAGTaskCommand) (seam.DAGMutation, error) {
	ctx, flushNotifications := conversation.StateNotificationScope(ctx)
	defer flushNotifications()
	release, err := s.tryRunAdmission(ctx, cmd.RunID, autoRetryFrom(ctx))
	if err != nil {
		return seam.DAGMutation{}, controlNotStarted{err}
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer releaseAdmission(release, notices)
	var out seam.DAGMutation
	run, err := s.admissionCopyRun(ctx, cmd.RunID)
	if err != nil {
		return out, err
	}
	if !autoRetryFrom(ctx) {
		if neverStartedTask(run.task(cmd.TaskID)) {
			out = seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(),
				RunID: cmd.RunID, TaskID: cmd.TaskID, Revision: s.catalogRevision(), Disposition: "not_started"}
			s.log.Info("DAG retry found task not started", "module", "dag", "receipt", true, "run_id", cmd.RunID,
				"task_id", cmd.TaskID, "command_id", cmd.CommandID, "cause", "task_has_no_attempt", "effect", "no-op")
			return out, nil
		}
	}
	producer, _, err := s.OpenWorkProducer(ctx, s.lifetime, cmd.RunID)
	if err != nil {
		return out, err
	}
	t, old, err := s.controlTarget(run, cmd)
	if err != nil {
		return out, err
	}
	if t.QueuedRetry != nil {
		return out, held("retry_already_queued", "This task has a queued public Retry.")
	}
	if autoRetryFrom(ctx) && (!t.waitingToRetry() || t.Retry.AttemptID != old.ID || old.ID != cmd.ExpectedAttemptID) {
		return out, held("retry_wait_ended", "The automatic retry wait ended before admission.")
	}
	if old.AdmissionPending != nil {
		return out, held("admission_incomplete", "The prior child admission must settle before retry.")
	}
	grant, err := s.qualifyRetry(ctx, run, cmd, old)
	if err != nil {
		return out, err
	}
	receipts, err := detachRetryReceipt(grant.native)
	if err != nil {
		return out, err
	}
	receipts.direct, receipts.by = grant.direct, grant.by
	attempt, err := s.admitTaskLocked(withRunReopen(ctx, grant.reopen), producer, cmd.RunID, cmd.TaskID, true, receipts.retainedNative)
	if err != nil {
		return out, err
	}
	s.logRunReopened(ctx, grant.reopen, cmd.RunID, cmd.TaskID)
	out = seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), RunID: cmd.RunID, TaskID: cmd.TaskID, AttemptID: attempt.AttemptID, Disposition: "retried"}
	out.NativeAbandonRetry = receipts.returnedNative
	err = s.recordRetryReceipt(ctx, cmd, attempt.AttemptID, old.ID, receipts, out)
	if marker := controlReplayFromContext(ctx); marker != nil && marker.Result.Revision != 0 {
		out = marker.Result
	} else {
		out.Revision = s.catalogRevision()
	}
	if err == nil {
		s.admissionLogger(ctx).Info("DAG attempt retried", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "source_attempt_id", old.ID, "attempt_id", attempt.AttemptID, "command_id", cmd.CommandID,
			"retried_by", grant.by.Actor, "direct", grant.direct, "run_reopened", grant.reopen != nil && grant.reopen.reopened, "receipt", true)
	}
	return out, err
}
