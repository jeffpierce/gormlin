package dag

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func queueRetryForExecution(t *testing.T, f *retryFixture, reason ...string) (seam.DAGTaskCommand, queuedRetryDoc) {
	t.Helper()
	source := &attemptDoc{ID: seam.NewOpaqueID(), Ordinal: 1, State: "failed", ConfigRevision: f.auth.Current().Revision, CreatedAt: now()}
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		task := r.task("task")
		task.Attempts, task.Current, task.State = []*attemptDoc{source}, source.ID, "failed"
		refreshRunState(r)
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cmd := seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionRetry, RunID: f.run, TaskID: "task"}
	if len(reason) > 0 {
		cmd.Reason = reason[0]
	}
	out, err := f.s.QueuePlainRetry(f.ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	run, _, err := f.s.exactRun(f.run)
	if err != nil {
		t.Fatal(err)
	}
	q := run.task("task").QueuedRetry
	if q == nil || q.AttemptID != out.AttemptID {
		t.Fatalf("saved queue does not match receipt: %+v, %+v", q, out)
	}
	return cmd, *q
}

func TestExecuteQueuedRetryExactOnceAndBusy(t *testing.T) {
	f := newRetryFixture(t)
	cmd, q := queueRetryForExecution(t, f)
	key := QueuedRetryKey{RunID: f.run, TaskID: cmd.TaskID, CommandID: cmd.CommandID}
	// The background gate must not be needed by this run. Same-run
	// ownership must refuse quickly without consuming the queue.
	f.s.admit.Lock()
	defer f.s.admit.Unlock()
	release, err := f.s.tryRunAdmission(f.ctx, f.run, false)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- f.s.ExecuteQueuedRetry(f.ctx, key) }()
	requireQueueCause(t, <-result, "admission_busy")
	release()

	reentries := 0
	unsubscribe := f.s.conversations.ObserveWorkChanges(func(change conversation.WorkChange) {
		if change != conversation.WorkChangeEnrollment {
			return
		}
		reentries++
		if err := f.s.ExecuteQueuedRetry(f.ctx, key); err != nil {
			t.Errorf("enrollment observer could not reenter: %v", err)
		}
	})
	defer unsubscribe()
	if err := f.s.ExecuteQueuedRetry(f.ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ExecuteQueuedRetry(f.ctx, key); err != nil {
		t.Fatal(err)
	}
	run, _, err := f.s.exactRun(f.run)
	if err != nil {
		t.Fatal(err)
	}
	task := run.task(cmd.TaskID)
	a := run.currentAttempt(task)
	if task.QueuedRetry != nil || len(task.Attempts) != 2 || a == nil || a.ID != q.AttemptID || a.Admission == nil ||
		a.Admission.CommandID != q.ChildCommandID || a.AdmissionPending != nil || reentries != 1 {
		t.Fatalf("wanted one exact enrolled retry, got task=%+v attempt=%+v enrollments=%d", task, a, reentries)
	}
}

func TestExecuteQueuedRetrySavedFencePreventsEnrollment(t *testing.T) {
	for _, action := range []seam.DAGTaskAction{seam.DAGActionCancel, seam.DAGActionStopRun} {
		t.Run(string(action), func(t *testing.T) {
			f := newRetryFixture(t)
			cmd, q := queueRetryForExecution(t, f)
			key := QueuedRetryKey{RunID: f.run, TaskID: cmd.TaskID, CommandID: cmd.CommandID}
			control := cmd
			control.Action, control.CommandID = action, seam.NewOpaqueID()
			decision, _, err := f.s.PrepareStop(f.ctx, control)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.s.mutateRun(f.run, true, func(r *runDoc) error {
				task := r.task(cmd.TaskID)
				task.QueuedRetry = nil
				a := &attemptDoc{ID: q.AttemptID, State: "pending", AdmissionPending: &seam.ChildCreateCommand{CommandID: q.ChildCommandID},
					RetryChildEntered: true, QueuedRetryCommandID: q.CommandID}
				task.Attempts = append(task.Attempts, a)
				task.Current, task.State = a.ID, "pending"
				r.State = "running"
				r.touch()
				return nil
			}, nil); err != nil {
				t.Fatal(err)
			}
			e := &queuedExecution{key: key, queued: q}
			publish := func() error {
				t.Fatal("a fenced attempt reached publication")
				return nil
			}
			requireQueueCause(t, f.s.activateQueuedChild(f.ctx, e, publish), "admission_stopped")
			if _, err := f.s.RecordStop(f.ctx, decision); err != nil {
				t.Fatal(err)
			}
			requireQueueCause(t, f.s.activateQueuedChild(f.ctx, e, publish), "admission_stopped")
			late := seam.ChildAdmission{CommandID: q.ChildCommandID, WorkOriginID: "late-origin", ReceiptID: "late-receipt"}
			if err := f.s.retainAdmittedChild(f.ctx, f.run, cmd.TaskID, q.AttemptID, late); err != nil {
				t.Fatal(err)
			}
			withLateChild, _, err := f.s.exactRun(f.run)
			if err != nil {
				t.Fatal(err)
			}
			if len(withLateChild.Cancels) != 1 || withLateChild.Cancels[0].WorkOriginID != late.WorkOriginID {
				t.Fatalf("late child was not cancelled by its exact origin: %+v", withLateChild.Cancels)
			}
			// Model cold recovery when the child-retention write was never confirmed.
			if err := f.s.mutateRun(f.run, true, func(r *runDoc) error {
				_, a := r.attempt(q.AttemptID)
				a.Admission, a.WorkOriginID = nil, ""
				r.touch()
				return nil
			}, nil); err != nil {
				t.Fatal(err)
			}
			f.open()
			if err := f.s.RecoverAdmissions(f.ctx, f.run); err != nil {
				t.Fatal(err)
			}
			saved, _, err := f.s.exactRun(f.run)
			if err != nil {
				t.Fatal(err)
			}
			task := saved.task(cmd.TaskID)
			a := saved.currentAttempt(task)
			if a.AdmissionPending == nil || a.Reason != reasonRetryChildUnconfirmed || !a.CancelRequested {
				t.Fatalf("recovery discarded uncertain child evidence: %+v", a)
			}
		})
	}
}

func TestExecuteQueuedRetryUnenteredReservationNeedsFreshRetry(t *testing.T) {
	f := newRetryFixture(t)
	cmd, q := queueRetryForExecution(t, f)
	key := QueuedRetryKey{RunID: f.run, TaskID: cmd.TaskID, CommandID: cmd.CommandID}
	if err := f.s.mutateRun(f.run, true, func(r *runDoc) error {
		task := r.task(cmd.TaskID)
		task.QueuedRetry = nil
		a := &attemptDoc{ID: q.AttemptID, Ordinal: 2, State: "pending", ConfigRevision: f.auth.Current().Revision,
			AdmissionPending: &seam.ChildCreateCommand{CommandID: q.ChildCommandID}, QueuedRetryCommandID: q.CommandID}
		task.Attempts = append(task.Attempts, a)
		task.Current, task.State = a.ID, "pending"
		r.touch()
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	f.open()
	if err := f.s.RecoverAdmissions(f.ctx, f.run); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ExecuteQueuedRetry(f.ctx, key); err != nil {
		t.Fatal(err)
	}
	r, _, err := f.s.exactRun(f.run)
	if err != nil {
		t.Fatal(err)
	}
	task := r.task(cmd.TaskID)
	a := r.currentAttempt(task)
	if len(task.Attempts) != 2 || a.State != "failed" || a.AdmissionPending != nil || a.Reason != "retry_interrupted_before_child" {
		t.Fatalf("unentered reservation was not settled as a failed start: %+v", a)
	}
	cmd.CommandID = seam.NewOpaqueID()
	out, err := f.s.QueuePlainRetry(f.ctx, cmd)
	if err != nil || out.AttemptID == q.AttemptID {
		t.Fatalf("fresh retry: %+v %v", out, err)
	}
}

func TestExecuteQueuedRetryWaitsForThePreviousChild(t *testing.T) {
	for _, settled := range []string{"cancelled", "completed"} {
		t.Run(settled, func(t *testing.T) {
			f := newRetryFixture(t)
			cmd, q := queueRetryForExecution(t, f)
			key := QueuedRetryKey{RunID: f.run, TaskID: cmd.TaskID, CommandID: cmd.CommandID}
			changeSource := func(state string) {
				t.Helper()
				if err := f.s.mutateRun(f.run, true, func(run *runDoc) error {
					task := run.task(cmd.TaskID)
					task.QueuedRetry.WaitForSource = true
					source := run.currentAttempt(task)
					source.State, source.CancelRequested = state, true
					run.touch()
					return nil
				}, nil); err != nil {
					t.Fatal(err)
				}
			}
			changeSource("pending")
			requireQueueCause(t, f.s.ExecuteQueuedRetry(f.ctx, key), reasonRetrySourceStopping)
			waiting, _, err := f.s.exactRun(f.run)
			if err != nil {
				t.Fatal(err)
			}
			task := waiting.task(cmd.TaskID)
			if task.QueuedRetry == nil || task.QueuedRetry.AttemptID != q.AttemptID || len(task.Attempts) != 1 {
				t.Fatalf("the replacement ran or disappeared while its source still waited: %+v", task)
			}
			changeSource(settled)
			executeErr := f.s.ExecuteQueuedRetry(f.ctx, key)
			run, _, err := f.s.exactRun(f.run)
			if err != nil {
				t.Fatal(err)
			}
			task = run.task(cmd.TaskID)
			if settled == "completed" {
				requireQueueCause(t, executeErr, "retry_completed")
				if task.QueuedRetry != nil || task.State != "completed" || len(task.Attempts) != 1 {
					t.Fatalf("a late successful source should complete the task: %+v", task)
				}
			} else if executeErr != nil || task.QueuedRetry != nil || task.Current != q.AttemptID || len(task.Attempts) != 2 {
				t.Fatalf("expected one exact replacement after cancellation, got %+v %v", task, executeErr)
			}
		})
	}
}

func TestExecuteQueuedRetryColdWorktreeCheckpointHolds(t *testing.T) {
	f := newRetryFixture(t)
	cmd, q := queueRetryForExecution(t, f)
	key := QueuedRetryKey{RunID: f.run, TaskID: cmd.TaskID, CommandID: cmd.CommandID}
	if err := f.s.mutateRun(f.run, true, func(r *runDoc) error {
		r.task(cmd.TaskID).QueuedRetry.GitStarted = true
		r.touch()
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	f.open()
	requireQueueCause(t, f.s.ExecuteQueuedRetry(f.ctx, key), reasonRetryGitUnconfirmed)
	if keys, err := f.s.PendingRetryKeys(f.run); err != nil || len(keys) != 0 {
		t.Fatalf("held worktree remained runnable: %+v %v", keys, err)
	}
	run, _, err := f.s.exactRun(f.run)
	if err != nil {
		t.Fatal(err)
	}
	task := run.task(cmd.TaskID)
	if len(task.Attempts) != 1 || task.Current != q.SourceAttemptID || task.QueuedRetry == nil ||
		task.QueuedRetry.Blocked != reasonRetryGitUnconfirmed || task.QueuedRetry.AttemptID != q.AttemptID {
		t.Fatalf("worktree recovery lost the retained queue: %+v", task)
	}
}
