package jobs

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A progress report that arrives after the action already ended must not fail
// the control that took effect: the earlier record stands and nothing changes.
func TestSetActionAfterFinalStateIsASuccessThatChangesNothing(t *testing.T) {
	ctx := context.Background()
	_, store, job := actionFixture(t)
	command := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "stop"}
	if _, err := store.AdmitCancel(ctx, command); err != nil {
		t.Fatal(err)
	}
	stopped, err := store.SetAction(ctx, job.JobTarget, command.CommandID, job.Owner, seam.JobActionStopped, "job_cancelled_group_stopped")
	if err != nil || stopped.State != seam.JobActionStopped {
		t.Fatalf("final progress: %+v, %v", stopped, err)
	}
	for _, report := range []struct {
		state  seam.JobActionState
		reason string
	}{{seam.JobActionRequested, "termination_requested"}, {seam.JobActionStopped, "another_reason"}, {seam.JobActionFailed, "termination_request_failed"}} {
		got, err := store.SetAction(ctx, job.JobTarget, command.CommandID, job.Owner, report.state, report.reason)
		if err != nil {
			t.Fatalf("late %s report failed the control: %v", report.state, err)
		}
		if got.State != seam.JobActionStopped || got.ReasonCode != "job_cancelled_group_stopped" {
			t.Fatalf("late %s report changed the recorded action: %+v", report.state, got)
		}
	}
}
