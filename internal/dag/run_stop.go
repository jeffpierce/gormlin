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
	if cmd.ExpectedRunRevision != 0 {
		return invalid("task_run_revision", "Task cancel and retry do not accept a run revision.")
	}
	return nil
}

// stopRun fences the run: nothing new is admitted, tasks without an attempt
// are cancelled, and every live attempt gets a cancel request.
func (s *Store) stopRun(_ context.Context, cmd seam.DAGTaskCommand) (seam.DAGMutation, error) {
	receiptID := seam.NewOpaqueID()
	err := s.mutate(cmd.RunID, func(r *runDoc) error {
		if r.Principal != string(cmd.Endpoint.PrincipalID) {
			return invalid("principal_scope", "DAG Stop principal does not match this run.")
		}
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
		if r.Revision != cmd.ExpectedRunRevision {
			return typed(seam.CodeGenerationStale, seam.PhaseValidation, "run_revision_stale", "The selected DAG run changed; refresh before issuing Stop.")
		}
		r.StopRequested = true
		for _, t := range r.Tasks {
			if t.Current == "" && t.State != "completed" && t.State != "failed" && t.State != "cancelled" {
				t.State, t.Reason = "cancelled", "run_stopped_before_admission"
			}
		}
		queueRunStopCancels(r)
		refreshRunState(r)
		l := r.appendLog("run_stop_requested", "", "", "run_stop_fence", "")
		l.CommandID, l.ReceiptID = string(cmd.CommandID), string(receiptID)
		r.touch()
		return nil
	})
	if err != nil {
		return seam.DAGMutation{}, err
	}
	out := seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: receiptID, RunID: cmd.RunID, Revision: s.catalogRevision(), Disposition: "stop_requested"}
	s.log.Info("DAG run Stop admitted", "module", "dag", "run_id", out.RunID, "command_id", out.CommandID, "disposition", out.Disposition)
	return out, nil
}

// queueRunStopCancels requests cancellation of every non-terminal current attempt.
func queueRunStopCancels(r *runDoc) {
	for _, t := range r.Tasks {
		a := r.currentAttempt(t)
		if a == nil || a.State == "completed" || a.State == "failed" || a.State == "cancelled" {
			continue
		}
		a.CancelRequested = true
		queued := false
		for _, c := range r.Cancels {
			if c.AttemptID == a.ID {
				queued = true
			}
		}
		if !queued {
			r.Cancels = append(r.Cancels, &cancelDoc{CommandID: seam.NewOpaqueID(), TaskID: t.ID, AttemptID: a.ID, WorkOriginID: a.WorkOriginID, CreatedAt: now()})
		}
	}
}
