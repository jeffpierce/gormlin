package dag

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func stopControlFixture(t *testing.T, withOrigin bool) (*retryFixture, seam.DAGTaskCommand) {
	t.Helper()
	f := newRetryFixture(t)
	endpoint, err := f.s.conversations.OpenEndpoint(f.ctx, seam.NewOpaqueID())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.s.conversations.CloseEndpoint(f.ctx, endpoint); err != nil {
			t.Error(err)
		}
	})
	err = f.s.mutate(f.run, func(r *runDoc) error {
		r.Principal = string(endpoint.PrincipalID)
		task := r.task("task")
		task.State, task.Current = "running", "first"
		attempt := &attemptDoc{ID: "first", State: "running"}
		if withOrigin {
			attempt.WorkOriginID = "first-child"
		}
		task.Attempts = []*attemptDoc{attempt}
		r.State = "running"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f.open() // a cold DAG registry over the saved run and conversation
	return f, seam.DAGTaskCommand{Endpoint: endpoint, Action: seam.DAGActionCancel, RunID: f.run,
		TaskID: "task", CommandID: "cancel", ExpectedAttemptID: "stale-hint"}
}

func TestStopDecisionReadsExactRunAndKeepsSelectedAttempt(t *testing.T) {
	f, cmd := stopControlFixture(t, true)
	s := f.s
	type result struct {
		decision StopDecision
		targets  []CancelWork
		err      error
	}
	qualified := make(chan result, 1)
	writer := s.runLock(f.run)
	writer.Lock()
	s.mu.Lock()
	go func() {
		d, targets, err := s.PrepareStop(f.ctx, cmd)
		if err == nil {
			_, _, err = s.OpenStopProducer(f.ctx, f.ctx, f.run)
		}
		qualified <- result{d, targets, err}
	}()
	var got result
	select {
	case got = <-qualified:
		s.mu.Unlock()
		writer.Unlock()
	case <-time.After(3 * time.Second):
		s.mu.Unlock()
		writer.Unlock()
		t.Fatal("Stop decision or producer read waited on the same run writer or registry")
	}
	if got.err != nil || len(got.targets) != 1 || got.targets[0].AttemptID != "first" || got.targets[0].WorkOriginID != "first-child" {
		t.Fatalf("selection = %+v, %v", got.targets, got.err)
	}

	// Save a replacement as if Retry won while the caller sent the stop.
	if err := s.mutate(f.run, func(r *runDoc) error {
		task := r.task("task")
		task.Attempts[0].State = "failed"
		task.Attempts = append(task.Attempts, &attemptDoc{ID: "second", State: "running", WorkOriginID: "second-child"})
		task.Current = "second"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	receipt, err := s.RecordStop(f.ctx, got.decision)
	if err != nil || receipt.AttemptID != "first" || receipt.Disposition != "already_terminal" {
		t.Fatalf("record = %+v, %v", receipt, err)
	}
	run, _, err := s.exactRun(f.run)
	if err != nil || run.currentAttempt(run.task("task")).CancelRequested || len(run.Cancels) != 0 {
		t.Fatalf("replacement was affected by the first decision: %+v, %v", run, err)
	}
	next, err := s.StopTargets(f.ctx, cmd)
	if err != nil || len(next) != 1 || next[0].AttemptID != "second" || next[0].WorkOriginID != "second-child" {
		t.Fatalf("new Cancel selected %+v, %v after Retry", next, err)
	}
}

func TestStopDecisionFenceSurvivesBulkLoadAndReachesLateOrigin(t *testing.T) {
	for _, action := range []seam.DAGTaskAction{seam.DAGActionCancel, seam.DAGActionStopRun} {
		t.Run(string(action), func(t *testing.T) {
			f, cmd := stopControlFixture(t, false)
			s := f.s
			cmd.Action = action
			var notices []func()
			staged, err := s.loadRuns(&notices)
			if err != nil {
				t.Fatal(err)
			}
			decision, targets, err := s.PrepareStop(f.ctx, cmd)
			if err != nil || len(targets) != 0 {
				t.Fatalf("selection before origin = %+v, %v", targets, err)
			}
			if _, err = s.RecordStop(f.ctx, decision); err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			s.publishLoadedRunsLocked(staged)
			s.mu.Unlock()
			if err = s.retainAdmittedChild(f.ctx, f.run, "task", "first", seam.ChildAdmission{WorkOriginID: "late-child"}); err != nil {
				t.Fatal(err)
			}
			run, _, err := s.exactRun(f.run)
			if err != nil {
				t.Fatal(err)
			}
			if !run.currentAttempt(run.task("task")).CancelRequested || len(run.Cancels) != 1 ||
				run.Cancels[0].AttemptID != "first" || run.Cancels[0].WorkOriginID != "late-child" {
				t.Fatalf("bulk projection erased the fence or late origin was missed: %+v", run.Cancels)
			}
		})
	}
}
