package dag

import "github.com/jeffpierce/gormlin/internal/jobfiles"

// The causes the jobs envelope carries for a held run; the alerts reader copies
// them into the hold event so the toast can say which kind of wait it is.
const (
	causeWorkerQuestion      = "worker_question"
	causeBlockedByFailedTask = "blocked_by_failed_tasks"
	causeAdmissionHeld       = "admission_held"
	causeInterruptedTasks    = "interrupted_tasks"
	causeDispatchStalled     = "dispatch_stalled" // an admitted attempt's child never started (dispatch_stall.go)
)

// runCause says why a run is in its envelope state. Only a held run has one
// here: a worker is waiting on the operator, or tasks failed or were cancelled
// and the tasks that depend on them cannot run, or tasks stopped before they
// finished and wait to be retried, or admission refused a ready task and the
// advance loop is retrying it.
func runCause(r *runDoc, envState string) string {
	if envState != jobfiles.StateHeld {
		return ""
	}
	for _, t := range r.Tasks {
		if t.State == "held" && t.Reason == "operator_wait" {
			return causeWorkerQuestion
		}
	}
	for _, t := range r.Tasks {
		if t.State == "held" && t.Reason == reasonDispatchStalled {
			return causeDispatchStalled
		}
	}
	interrupted := false
	for _, t := range r.Tasks {
		if t.State == "failed" || t.State == "cancelled" {
			return causeBlockedByFailedTask
		}
		interrupted = interrupted || t.State == "interrupted"
	}
	if interrupted {
		return causeInterruptedTasks
	}
	return causeAdmissionHeld
}
