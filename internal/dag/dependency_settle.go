package dag

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// settleImpossibleDependents ends a reviewer whose escalation can never start:
// its last verdict escalates the task it reviewed, and that task is terminal
// without success and has no queued retry. Queued retries retain their chance
// to replace that parent.
//
// Only that reviewer shape is settled. A dependent that never started (no
// current attempt) stays pending under a failed or cancelled parent, so the run
// holds for the operator and a later retry of the parent revives it; settling
// it would end the run and lose that retry path (zombie review of 3da554a14,
// TestTransientRetryGivesUpAtTheBudget).
func settleImpossibleDependents(rec *transitions, r *runDoc) bool {
	changed := false
	for _, task := range r.Tasks {
		if task.State != "pending" || task.QueuedRetry != nil || r.StopRequested {
			continue
		}
		dependency := terminalDependency(r, task)
		if dependency == nil {
			continue
		}
		if task.Current == "" {
			continue
		}
		attempt := r.currentAttempt(task)
		if attempt == nil || attempt.State != "completed" || attempt.Verdict == nil ||
			attempt.Verdict.Outcome != seam.DAGVerdictEscalating || attempt.Verdict.ReviewedTaskID != dependency.ID {
			continue
		}
		cause := "dependency_failed"
		if dependency.State == "cancelled" {
			cause = "dependency_cancelled"
			if attempt != nil && attempt.Verdict != nil && attempt.Verdict.ReviewedTaskID == dependency.ID {
				cause = "reviewed_task_cancelled"
			}
		} else if attempt != nil && attempt.Verdict != nil && attempt.Verdict.ReviewedTaskID == dependency.ID {
			cause = "reviewed_task_failed"
		}
		task.State, task.Reason = "cancelled", cause
		r.appendLog("task_cancelled", string(task.ID), string(task.Current), cause, "")
		rec.add(transition{name: "dependency_settled", task: task.ID, attempt: task.Current,
			operation: operationOf(attempt), cause: holdCause(cause), fields: []slog.Attr{
				slog.Bool("receipt", true),
				slog.String("cause", cause), slog.String("dependency_task_id", string(dependency.ID)),
				slog.String("dependency_state", dependency.State), slog.String("task_state", task.State)}})
		changed = true
	}
	return changed
}

func terminalDependency(r *runDoc, task *taskDoc) *taskDoc {
	if task == nil {
		return nil
	}
	if attempt := r.currentAttempt(task); attempt != nil && attempt.State == "completed" && attempt.Verdict != nil &&
		attempt.Verdict.Outcome == seam.DAGVerdictEscalating {
		for _, edge := range r.Edges {
			if edge.Child == task.ID && edge.Parent == attempt.Verdict.ReviewedTaskID {
				if parent := r.task(edge.Parent); terminalWithoutRetry(parent) {
					return parent
				}
			}
		}
	}
	for _, edge := range r.Edges {
		if edge.Child != task.ID {
			continue
		}
		if parent := r.task(edge.Parent); terminalWithoutRetry(parent) {
			return parent
		}
	}
	return nil
}

func terminalWithoutRetry(task *taskDoc) bool {
	return task != nil && task.QueuedRetry == nil && (task.State == "failed" || task.State == "cancelled")
}

func operationOf(a *attemptDoc) string {
	if a == nil {
		return ""
	}
	return a.OperationID
}
