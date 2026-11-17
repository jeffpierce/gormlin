package dag

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// A held run says whether a worker waits on the operator or failed tasks block
// it; the Dock badge and the toast read this, so a stuck run is not reported as
// a worker question.
func TestRunCauseSeparatesWorkerQuestionFromFailedTasks(t *testing.T) {
	stuck := &runDoc{Tasks: []*taskDoc{{State: "failed"}, {State: "cancelled"}, {State: "pending"}}}
	if got := runCause(stuck, jobfiles.StateHeld); got != "blocked_by_failed_tasks" {
		t.Fatalf("stuck run cause = %q", got)
	}
	asking := &runDoc{Tasks: []*taskDoc{{State: "held", Reason: "operator_wait"}, {State: "pending"}}}
	if got := runCause(asking, jobfiles.StateHeld); got != "worker_question" {
		t.Fatalf("worker hold cause = %q", got)
	}
	waiting := &runDoc{Tasks: []*taskDoc{{State: "completed"}, {State: "held", Reason: "admission_refused"}}}
	if got := runCause(waiting, jobfiles.StateHeld); got != "admission_held" {
		t.Fatalf("admission-refused cause = %q", got)
	}
	cut := &runDoc{Tasks: []*taskDoc{{State: "completed"}, {State: "interrupted"}, {State: "pending"}}}
	if got := runCause(cut, jobfiles.StateHeld); got != "interrupted_tasks" {
		t.Fatalf("interrupted-only run cause = %q", got)
	}
	if got := runCause(stuck, jobfiles.StateRunning); got != "" {
		t.Fatalf("running run cause = %q", got)
	}
}
