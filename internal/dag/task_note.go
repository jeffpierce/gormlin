package dag

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// attachTaskNote places one bounded orchestrator note on a task's next attempt.
func (s *Store) attachTaskNote(ctx context.Context, cmd seam.DAGTaskCommand) (out seam.DAGMutation, err error) {
	by, err := s.reviewRuler(ctx, cmd)
	if err != nil {
		return out, err
	}
	// Admission plans from a private run snapshot. Do not acknowledge a note
	// while that snapshot is being turned into a child input: it could otherwise
	// be cleared by reservation without ever reaching the child.
	release, err := s.tryRunAdmission(ctx, cmd.RunID, false)
	if err != nil {
		return out, err
	}
	defer release()
	out = seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), RunID: cmd.RunID, TaskID: cmd.TaskID, Disposition: "noted"}
	err = s.admissionMutate(ctx, cmd.RunID, func(r *runDoc) error {
		if err := qualifyRunPrincipal(r.Principal, cmd.Endpoint.PrincipalID); err != nil {
			return err
		}
		t := r.task(cmd.TaskID)
		if t == nil {
			return invalid("task_missing", "The DAG task does not exist.")
		}
		a := r.currentAttempt(t)
		if t.State == "running" || a != nil && (a.State == "running" || a.State == "pending" && a.AdmissionPending == nil) {
			op := "unknown"
			if a != nil && a.OperationID != "" {
				op = a.OperationID
			}
			return held("task_note_running", "This task is running; use jobs worker_steer for operation "+op+".")
		}
		ready := t.State == "pending" || t.State == "ready" || t.State == "held" && (t.Pending != nil || t.waitingToRetry() || a != nil && terminalAttempt(a.State))
		if !ready {
			return held("task_note_not_waiting", "The task has no next attempt waiting for admission.")
		}
		if t.PendingNote != nil {
			return held("task_note_already_pending", "A note is already attached to this task's next attempt.")
		}
		t.PendingNote = &taskNoteDoc{Text: by.Reason, Actor: by.Actor, CreatedAt: now()}
		r.touch()
		row := r.appendLog("task_note_attached", string(t.ID), "", "bytes="+strconv.Itoa(len(by.Reason)), "")
		row.CommandID, row.ReceiptID = string(cmd.CommandID), string(out.ReceiptID)
		out.Revision = r.Revision
		attachControlReplayMarker(ctx, r, out)
		return nil
	})
	if err == nil {
		s.admissionLogger(ctx).Info("DAG task note attached", "module", "dag", "receipt", true, "run_id", cmd.RunID, "task_id", cmd.TaskID, "bytes", len(by.Reason))
	}
	return out, err
}

func (s *Store) logTaskNoteRefusal(ctx context.Context, cmd seam.DAGTaskCommand, err error) {
	cause := diagnosticCause(err)
	workerOperationID := ""
	var typed seam.TypedError
	if errors.As(err, &typed) {
		if typed.UnderlyingCause.Type != "" {
			cause = typed.UnderlyingCause.Type
		}
		const prefix = "This task is running; use jobs worker_steer for operation "
		if strings.HasPrefix(typed.Message, prefix) {
			workerOperationID = strings.TrimSuffix(strings.TrimPrefix(typed.Message, prefix), ".")
		}
	}
	s.admissionLogger(ctx).Warn("DAG task note refused", "module", "dag", "receipt", true, "run_id", cmd.RunID,
		"task_id", cmd.TaskID, "operation_id", operationID(cmd), "worker_operation_id", workerOperationID, "cause", cause)
}

func operationID(cmd seam.DAGTaskCommand) string {
	if cmd.Actor != nil {
		return string(cmd.Actor.OperationID)
	}
	return ""
}
