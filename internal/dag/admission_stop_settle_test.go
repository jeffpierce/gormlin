package dag

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// stop_run on a run whose reserved attempt lost its admission (failed or discarded before any child
// was retained) leaves nothing that could ever settle it; recovery cancels the attempt and the run ends.
func TestStopRunSettlesAnAttemptWhoseAdmissionFailed(t *testing.T) {
	f := newGoalHoldFixture(t, "a")
	if err := f.s.mutate(f.run.RunID, func(r *runDoc) error {
		task := r.task("a")
		command := seam.ChildCreateCommand{CommandID: "admission-command"}
		task.Attempts = append(task.Attempts, &attemptDoc{ID: "attempt-2", Ordinal: 1, State: "pending", Reason: "admission_incomplete", AdmissionPending: &command, CancelRequested: true})
		task.Current, task.State, task.Reason = "attempt-2", "pending", "admission_incomplete"
		r.State, r.StopRequested = "running", true
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.RecoverAdmissions(f.ctx, f.run.RunID); err != nil {
		t.Fatalf("recover: %v\n%s", err, f.logs.String())
	}
	var taskState, attemptState, runState string
	if err := f.s.read(f.run.RunID, func(r *runDoc) error {
		t := r.task("a")
		taskState, attemptState, runState = t.State, r.currentAttempt(t).State, r.State
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if taskState != "cancelled" || attemptState != "cancelled" || runState != "cancelled" {
		t.Fatalf("stopped run did not settle: task %s attempt %s run %s", taskState, attemptState, runState)
	}
}

// A run that is not stopped keeps its unverified admission pending, and recovery no longer holds the run.
func TestRunningRunKeepsAnUncertainAdmission(t *testing.T) {
	f := newGoalHoldFixture(t, "a")
	if err := f.s.mutate(f.run.RunID, func(r *runDoc) error {
		task := r.task("a")
		command := seam.ChildCreateCommand{CommandID: "admission-command"}
		task.Attempts = append(task.Attempts, &attemptDoc{ID: "attempt-2", Ordinal: 1, State: "pending", Reason: "admission_incomplete", AdmissionPending: &command})
		task.Current, task.State, task.Reason = "attempt-2", "pending", "admission_incomplete"
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.RecoverAdmissions(f.ctx, f.run.RunID); err != nil {
		t.Fatalf("an unverified admission held the whole run: %v", err)
	}
	kept := false
	if err := f.s.read(f.run.RunID, func(r *runDoc) error {
		kept = r.task("a").Attempts[len(r.task("a").Attempts)-1].AdmissionPending != nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !kept {
		t.Fatal("an unstopped run's uncertain admission was settled")
	}
}
