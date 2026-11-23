package dag

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// unverifiedAdmissions remembers, per attempt, the reason already logged, so a
// task held for an unverified child admission is reported when it starts and
// when the reason changes, not on every pass over the run.
var unverifiedAdmissions sync.Map

// noteUnverifiedAdmission logs that one task is held because its child
// admission cannot be verified. Only that task is held: the run's other tasks
// keep recovering and advancing.
func (s *Store) noteUnverifiedAdmission(runID, taskID, attemptID seam.OpaqueID, reason string) {
	if prior, ok := unverifiedAdmissions.Load(attemptID); ok && prior == reason {
		return
	}
	unverifiedAdmissions.Store(attemptID, reason)
	s.log.Warn("DAG task held: child admission unverified", "module", "dag", "run_id", runID, "task_id", taskID, "attempt_id", attemptID,
		"cause", reason, "effect", "this task is not started again and stays pending; the rest of the run continues")
}
