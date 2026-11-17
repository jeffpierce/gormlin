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

func validateControlStatic(cmd seam.DAGTaskCommand) (err error) {
	if cmd.Action != "cancel" && cmd.Action != "retry" && cmd.Action != "stop_run" && !isReviewHoldAction(cmd.Action) {
		return invalid("action", "DAG control action is unsupported")
	}
	ids := []seam.OpaqueID{cmd.CommandID, cmd.RunID}
	if cmd.Action != "stop_run" {
		ids = append(ids, cmd.TaskID, cmd.ExpectedAttemptID)
	}
	for _, id := range ids {
		if strings.TrimSpace(string(id)) == "" || len(id) > 512 {
			return invalid("identity", "DAG control identity is incomplete or oversized")
		}
	}
	if cmd.Action == "stop_run" {
		if err = validateRunStopShape(cmd); err != nil {
			return err
		}
	} else if err = validateTaskControlShape(cmd); err != nil {
		return err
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
	if err = s.qualifyReplayControlTarget(cmd); err != nil {
		return out, err
	}
	defer func() {
		if err != nil {
			s.log.Info("DAG control refused", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "attempt_id", cmd.ExpectedAttemptID, "action", cmd.Action, "cause", diagnosticCause(err))
		}
	}()
	if cmd.Action == "stop_run" {
		return s.stopRun(ctx, cmd)
	}
	if isReviewHoldAction(cmd.Action) {
		return s.reviewHoldControl(ctx, cmd)
	}
	if err = validateNativeRetryShape(cmd); err != nil {
		return out, err
	}
	if err = validateOrdinaryRetryShape(cmd); err != nil {
		return out, err
	}
	if cmd.Action == "cancel" {
		return s.requestCancel(ctx, cmd)
	}
	return s.retryAttempt(ctx, cmd)
}

// controlTarget checks that the run is the project lead's and the expected attempt is the
// task's current one, on a run that mutate or copyRun handed over.
func controlTarget(r *runDoc, cmd seam.DAGTaskCommand) (*taskDoc, *attemptDoc, error) {
	t := r.task(cmd.TaskID)
	if t == nil {
		return nil, nil, invalid("task_missing", "The DAG task does not exist.")
	}
	if t.Current != cmd.ExpectedAttemptID {
		return nil, nil, typed(seam.CodeGenerationStale, seam.PhaseValidation, "attempt_stale", "The selected DAG attempt is stale. Refresh its current attempt.")
	}
	a := r.currentAttempt(t)
	if a == nil {
		return nil, nil, invalid("attempt_missing", "The selected DAG attempt does not exist.")
	}
	return t, a, nil
}

func (s *Store) requestCancel(ctx context.Context, cmd seam.DAGTaskCommand) (seam.DAGMutation, error) {
	if err := lockAdmission(ctx, &s.activation); err != nil {
		return seam.DAGMutation{}, controlNotStarted{err}
	}
	var notices []func()
	defer s.releaseActivation(&notices)
	out := seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), RunID: cmd.RunID, TaskID: cmd.TaskID, AttemptID: cmd.ExpectedAttemptID, Disposition: "cancel_requested"}
	err := s.mutateWithNotices(cmd.RunID, func(r *runDoc) error {
		t, a, err := controlTarget(r, cmd)
		if err != nil {
			return err
		}
		if a.State == "completed" || a.State == "failed" || a.State == "cancelled" {
			return held("cancel_terminal", "The selected DAG attempt already has a terminal outcome")
		}
		if settled, err := cancelHeldTask(r, t, a); settled {
			if err == nil {
				out.Disposition = "cancelled"
				attachControlReplayMarker(ctx, r, out)
			}
			return err
		}
		if a.CancelRequested {
			return held("cancel_requested", "Cancellation was already requested. Refresh the saved outcome.")
		}
		a.CancelRequested = true
		if a.WorkOriginID != "" {
			r.Cancels = append(r.Cancels, &cancelDoc{CommandID: cmd.CommandID, TaskID: cmd.TaskID, AttemptID: a.ID, WorkOriginID: a.WorkOriginID, CreatedAt: now()})
		}
		r.appendLog("cancel_requested", string(cmd.TaskID), string(a.ID), "", "")
		r.touch()
		attachControlReplayMarker(ctx, r, out)
		return nil
	}, &notices)
	if marker := controlReplayFromContext(ctx); marker != nil && marker.Result.Revision != 0 {
		out = marker.Result
	} else {
		out.Revision = s.catalogRevision()
	}
	if err == nil {
		disposition := out.Disposition
		notices = append(notices, func() {
			s.log.Info("DAG cancel requested", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "attempt_id", cmd.ExpectedAttemptID, "command_id", cmd.CommandID,
				"disposition", disposition)
		})
	}
	return out, err
}

func (s *Store) retryAttempt(ctx context.Context, cmd seam.DAGTaskCommand) (seam.DAGMutation, error) {
	ctx, flushNotifications := conversation.StateNotificationScope(ctx)
	defer flushNotifications()
	if err := tryTaskAdmission(ctx, &s.admit); err != nil {
		return seam.DAGMutation{}, controlNotStarted{err}
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer s.releaseAdmission(notices)
	var out seam.DAGMutation
	// Freeze the original recovery authority before callbacks and before any
	// new admission. The returned receipt must not share its mutable graph
	// with either the caller's command or the run's retained receipt.
	cmd, receipts, err := detachRetryCommand(cmd)
	if err != nil {
		return out, err
	}
	producer, _, err := s.OpenWorkProducer(ctx, s.lifetime, cmd.RunID)
	if err != nil {
		return out, err
	}
	run, err := s.admissionCopyRun(ctx, cmd.RunID)
	if err != nil {
		return out, err
	}
	_, old, err := controlTarget(run, cmd)
	if err != nil {
		return out, err
	}
	if old.AdmissionPending != nil {
		return out, held("admission_incomplete", "The prior child admission must settle before retry.")
	}
	grant, err := s.qualifyRetry(ctx, producer, run, cmd, old.WorkOriginID)
	if err != nil {
		return out, err
	}
	receipts.direct, receipts.by = grant.direct, grant.by
	attempt, err := s.admitTaskLocked(withRunReopen(ctx, grant.reopen), producer, cmd.RunID, cmd.TaskID, true, cmd)
	if err != nil {
		return out, err
	}
	s.logRunReopened(ctx, grant.reopen, cmd.RunID, cmd.TaskID)
	out = seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), RunID: cmd.RunID, TaskID: cmd.TaskID, AttemptID: attempt.AttemptID, Disposition: "retried"}
	out.NativeAbandonRetry = receipts.returnedNative
	out.OrdinaryOrphanRetry = receipts.returnedOrdinary
	err = s.recordRetryReceipt(ctx, cmd, attempt.AttemptID, old.ID, receipts, out)
	if marker := controlReplayFromContext(ctx); marker != nil && marker.Result.Revision != 0 {
		out = marker.Result
	} else {
		out.Revision = s.catalogRevision()
	}
	if err == nil {
		s.admissionLogger(ctx).Info("DAG attempt retried", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "source_attempt_id", old.ID, "attempt_id", attempt.AttemptID, "command_id", cmd.CommandID,
			"retried_by", grant.by.Actor, "direct", grant.direct, "run_reopened", grant.reopen != nil && grant.reopen.reopened, "receipt", grant.direct != "")
	}
	return out, err
}
