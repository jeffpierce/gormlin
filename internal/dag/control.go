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
	if err = s.qualifyRetry(ctx, producer, run, cmd, old.WorkOriginID); err != nil {
		return out, err
	}
	attempt, err := s.admitTaskLocked(ctx, producer, cmd.RunID, cmd.TaskID, true, cmd)
	if err != nil {
		return out, err
	}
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
		s.admissionLogger(ctx).Info("DAG attempt retried", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "source_attempt_id", old.ID, "attempt_id", attempt.AttemptID, "command_id", cmd.CommandID)
	}
	return out, err
}

func (s *Store) qualifyRetry(ctx context.Context, p *conversation.WorkProducer, run *runDoc, cmd seam.DAGTaskCommand, origin seam.OpaqueID) error {
	if run.StopRequested {
		return held("run_stop_requested", "The DAG run has a durable Stop fence; no new attempt may be admitted.")
	}
	_, prior := run.attempt(cmd.ExpectedAttemptID)
	if prior != nil && prior.AdmissionAborted && prior.WorkOriginID == "" && prior.State == "cancelled" {
		if descendantAttempts(run, cmd.TaskID) {
			return held("retry_descendant", "A descendant attempt already accepted this predecessor")
		}
		return nil // Retained reservation proves no executable child was published.
	}
	observation, err := s.effectiveAttempt(ctx, p, run, cmd.TaskID, cmd.ExpectedAttemptID)
	if err != nil {
		return err
	}
	if observation.Outcome != seam.OutcomeFailed && observation.Outcome != seam.OutcomeCancelled &&
		observation.Source.Kind != "native_local_abandon" && observation.Source.Kind != "ordinary_local_abandon" {
		return held("retry_source", "Retry requires a current source-backed failed or cancelled outcome")
	}
	if retainedTerminalRetrySource(observation.Source.Kind) && (observation.Outcome == seam.OutcomeFailed || observation.Outcome == seam.OutcomeCancelled) {
		leftBehind, presenceErr := s.invocationsLeftBehind(origin)
		if presenceErr != nil {
			return presenceErr
		}
		if leftBehind {
			if descendantAttempts(run, cmd.TaskID) {
				return held("retry_descendant", "A descendant attempt already accepted this predecessor")
			}
			return nil // Exact retained result was requalified above; old dispatch is process-only.
		}
	}
	invocation, err := retrySelectedInvocation(ctx, s.conversations, origin, observation)
	if err != nil {
		return err
	}
	if observation.Outcome != seam.OutcomeFailed && observation.Outcome != seam.OutcomeCancelled {
		if observation.Source.Kind == "native_local_abandon" {
			if err = s.qualifyNativeRetry(ctx, run, cmd, string(origin), observation, invocation); err != nil {
				return err
			}
		} else if err = s.qualifyOrdinaryRetry(ctx, run, cmd, string(origin), observation, invocation); err != nil {
			return err
		}
	} else {
		if err = s.retryInvocationSettled(ctx, observation, invocation); err != nil {
			return err
		}
	}
	// Transient admission refusals remain owned by the enrolled executor.
	if observation.Source.Kind == "admission_decision" && observation.Error != nil {
		switch observation.Error.Code {
		case seam.CodeGenerationStale, seam.CodeConfigStale, seam.CodeConversationBusy:
			return held("retry_rebasable", "This admission is still being reconciled. Wait for its outcome or cancel the attempt first.")
		}
	}
	if descendantAttempts(run, cmd.TaskID) {
		return held("retry_descendant", "A descendant attempt already accepted this predecessor")
	}
	return nil
}

// descendantAttempts reports whether any task downstream of root has an attempt.
func descendantAttempts(run *runDoc, root seam.OpaqueID) bool {
	seen := map[seam.OpaqueID]bool{}
	queue := []seam.OpaqueID{root}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, e := range run.Edges {
			if e.Parent != cur || seen[e.Child] {
				continue
			}
			seen[e.Child] = true
			if t := run.task(e.Child); t != nil && len(t.Attempts) > 0 {
				return true
			}
			queue = append(queue, e.Child)
		}
	}
	return false
}

func retainedTerminalRetrySource(kind string) bool {
	switch kind {
	case "provider_result", "recovered_completion", "recovery_retirement", "operator_work_stop":
		return true
	}
	return false
}
