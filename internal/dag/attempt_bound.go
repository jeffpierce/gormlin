package dag

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// causeAttemptBound is the cause of a task that used every attempt the DAG allows it
// (maxAttempts) and so cannot be given another by a retry, a retry_at or a reviewer's order.
const causeAttemptBound = "attempt_bound"

// attemptBoundReached says the task's next attempt would exceed maxAttempts. Attempts the
// host started itself after a transient provider failure are bounded by their own wait
// budget and do not count (see autoRetriedAttempts). Admission uses the same test.
func attemptBoundReached(t *taskDoc) bool {
	return t != nil && len(t.Attempts)+1-autoRetriedAttempts(t) > maxAttempts
}

// attemptBoundText says what the bound is and what the operator can do instead.
func attemptBoundText() string {
	return fmt.Sprintf("This task has used all %d attempts a task may have, so no further attempt can start. Rule on it with accept_anyway (keep its latest result) or cancel_task.", maxAttempts)
}

// refuseAtAttemptBound is the typed refusal a retry or retry_at gets when the task is at the
// bound, with a receipt in the log so the refusal is visible without the caller's reply.
func (s *Store) refuseAtAttemptBound(runID seam.OpaqueID, t *taskDoc, action seam.DAGTaskAction) error {
	s.log.Info("DAG retry refused at the attempt limit", "module", "dag", "receipt", true, "run_id", runID, "task_id", t.ID, "action", action,
		"attempts", len(t.Attempts), "max_attempts", maxAttempts, "cause", causeAttemptBound,
		"effect", "nothing changed; no attempt was queued. The operator can accept_anyway or cancel_task")
	return held(causeAttemptBound, attemptBoundText())
}
