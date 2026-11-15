package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateRunStopShape(cmd seam.DAGTaskCommand) error {
	if cmd.ExpectedRunRevision <= 0 {
		return invalid("run_revision_missing", "Selected-run Stop requires the current run revision.")
	}
	if cmd.TaskID != "" || cmd.ExpectedAttemptID != "" {
		return invalid("run_stop_task_scope", "Selected-run Stop cannot include a task or attempt target.")
	}
	if cmd.Recovery != nil || cmd.AcknowledgeUnknownOutcome || cmd.NativeAbandonReceiptID != "" || cmd.OrphanReleaseReceiptID != "" || cmd.ExpectedSourceOperationID != "" {
		return invalid("run_stop_recovery_scope", "Selected-run Stop cannot include recovery coordinates.")
	}
	return nil
}

func validateTaskControlShape(cmd seam.DAGTaskCommand) error {
	return nil
}

// stopRun fences the run: nothing new is admitted, tasks without an attempt
// are cancelled, and every live attempt gets a cancel request.
func (s *Store) stopRun(ctx context.Context, cmd seam.DAGTaskCommand) (seam.DAGMutation, error) {
	if err := lockAdmission(ctx, &s.activation); err != nil {
		return seam.DAGMutation{}, controlNotStarted{err}
	}
	var notices []func()
	defer s.releaseActivation(&notices)
	receiptID := seam.NewOpaqueID()
	out := seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: receiptID, RunID: cmd.RunID, Disposition: "stop_requested"}
	err := s.mutateWithNotices(cmd.RunID, func(r *runDoc) error {
		if r.StopRequested {
			return held("run_stop_requested", "A Stop fence is already recorded for this run.")
		}
		if r.State == "completed" || r.State == "failed" || r.State == "cancelled" {
			return held("run_terminal", "The selected DAG run already has a terminal outcome.")
		}
		nonterminal := 0
		for _, t := range r.Tasks {
			if t.State != "completed" && t.State != "failed" && t.State != "cancelled" {
				nonterminal++
			}
		}
		if nonterminal == 0 {
			return held("run_terminal", "The selected DAG run already has only terminal task outcomes.")
		}
		r.StopRequested = true
		for _, t := range r.Tasks {
			if t.Current == "" && t.State != "completed" && t.State != "failed" && t.State != "cancelled" {
				t.State, t.Reason = "cancelled", "run_stopped_before_admission"
			}
		}
		queueRunStopCancels(r)
		settleStoppedTasks(r)
		refreshRunState(r)
		l := r.appendLog("run_stop_requested", "", "", "run_stop_fence", "")
		l.CommandID, l.ReceiptID = string(cmd.CommandID), string(receiptID)
		r.touch()
		attachControlReplayMarker(ctx, r, out)
		return nil
	}, &notices)
	if err != nil {
		return seam.DAGMutation{}, err
	}
	if marker := controlReplayFromContext(ctx); marker != nil && marker.Result.Revision != 0 {
		out = marker.Result
	} else {
		out.Revision = s.catalogRevision()
	}
	notices = append(notices, func() {
		s.log.Info("DAG run Stop admitted", "module", "dag", "run_id", out.RunID, "command_id", out.CommandID, "disposition", out.Disposition)
	})
	return out, nil
}

// queueRunStopCancels requests cancellation of every non-terminal current attempt.
func queueRunStopCancels(r *runDoc) {
	for _, t := range r.Tasks {
		a := r.currentAttempt(t)
		if a == nil || a.State == "completed" || a.State == "failed" || a.State == "cancelled" || a.State == string(seam.OutcomeInterrupted) {
			continue
		}
		queueAttemptCancel(r, t, a)
	}
}

// settleStoppedTasks cancels unresolved task/review decisions after Stop
// when their attempt is already terminal. The historical attempt outcome is
// retained unchanged; only the task and its pending escalation are settled.
func settleStoppedTasks(r *runDoc) bool {
	if !r.StopRequested {
		return false
	}
	changed := false
	for _, t := range r.Tasks {
		a := r.currentAttempt(t)
		if t.State == "completed" || t.State == "failed" || t.State == "cancelled" {
			continue
		}
		if t.State != string(seam.OutcomeInterrupted) && (a == nil || !terminalAttempt(a.State)) {
			continue
		}
		t.State, t.Reason, t.Pending = "cancelled", "run_stopped_after_interruption", nil
		r.appendLog("task_cancelled", string(t.ID), string(t.Current), "run_stopped_after_interruption", "")
		changed = true
	}
	return changed
}

// Reservations without an origin have no executable effect to cancel yet.
// Retain queues the same attempt if child identity arrives after the fence.
func queueAttemptCancel(r *runDoc, t *taskDoc, a *attemptDoc) {
	a.CancelRequested = true
	if a.WorkOriginID == "" {
		return
	}
	for _, c := range r.Cancels {
		if c.AttemptID == a.ID {
			return
		}
	}
	r.Cancels = append(r.Cancels, &cancelDoc{CommandID: seam.NewOpaqueID(), TaskID: t.ID, AttemptID: a.ID, WorkOriginID: a.WorkOriginID, CreatedAt: now()})
}
