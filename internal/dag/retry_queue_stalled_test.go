package dag

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestQueuedRetryStopsTheUndispatchedSource(t *testing.T) {
	ctx := context.Background()
	s, cmd := queuedRetryFixture(t)
	err := s.mutateRun(cmd.RunID, true, func(run *runDoc) error {
		task := run.task(cmd.TaskID)
		source := run.currentAttempt(task)
		source.State, source.Reason, source.Results = "pending", "", nil
		source.AdmittedAt = time.Now().Add(-2 * dispatchStallAfter).UTC().Format(time.RFC3339Nano)
		task.State, task.Reason = "pending", ""
		refreshRunState(run)
		run.touch()
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.homes.Jobs.Write(jobfiles.Job{ID: "origin-source", Kind: jobfiles.TrackedChildKind, State: jobfiles.StateRunning, Body: []byte("{}")}); err != nil {
		t.Fatal(err)
	}

	receipt, err := s.QueuePlainRetry(ctx, cmd)
	if err != nil || receipt.Disposition != reasonRetryQueued {
		t.Fatalf("queue an undispatched source: %+v %v", receipt, err)
	}
	run, _, err := s.exactRun(cmd.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := run.task(cmd.TaskID)
	if task.QueuedRetry == nil || !task.QueuedRetry.WaitForSource || task.QueuedRetry.AttemptID != receipt.AttemptID ||
		task.Current != "source" || len(task.Attempts) != 1 || !task.Attempts[0].CancelRequested ||
		len(run.Cancels) != 1 || run.Cancels[0].AttemptID != "source" || run.Cancels[0].WorkOriginID != "origin-source" {
		t.Fatalf("expected one fenced source and a separate queue: %+v, cancels: %+v", task, run.Cancels)
	}

	cancel := cmd
	cancel.Action, cancel.CommandID = seam.DAGActionCancel, "cancel-queued-retry"
	out, err := s.ControlDAG(ctx, cancel)
	if err != nil || out.Disposition != "cancelled" || out.AttemptID != receipt.AttemptID {
		t.Fatalf("cancel queued replacement: %+v %v", out, err)
	}
	run, _, err = s.exactRun(cmd.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task = run.task(cmd.TaskID)
	if task.QueuedRetry != nil || len(task.Attempts) != 1 || !task.Attempts[0].CancelRequested || len(run.Cancels) != 1 {
		t.Fatalf("withdrawing replacement must leave the old origin fenced: %+v, cancels: %+v", task, run.Cancels)
	}
}
