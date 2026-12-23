package dag

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestQueuedReviewerRerunEnrollsOnceOrYieldsToControl(t *testing.T) {
	for _, action := range []seam.DAGTaskAction{"", seam.DAGActionStopRun, seam.DAGActionCancel} {
		name := string(action)
		if name == "" {
			name = "enroll"
		}
		t.Run(name, func(t *testing.T) {
			f := newRetryFixture(t)
			source := &attemptDoc{ID: seam.NewOpaqueID(), Ordinal: 1, State: "completed", ConfigRevision: f.auth.Current().Revision, CreatedAt: now()}
			if err := f.s.mutate(f.run, func(r *runDoc) error {
				task := r.task("task")
				task.Spec.Reviews = "work"
				task.Attempts, task.Current = []*attemptDoc{source}, source.ID
				task.State, task.Reason = "held", "review_no_verdict"
				refreshRunState(r)
				r.touch()
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			cmd := seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionRetryAt, RetryChoice: "rerun", Reason: "Log a verdict.", RunID: f.run, TaskID: "task"}
			out, err := f.s.ControlDAG(f.ctx, cmd)
			if err != nil || out.Disposition != reasonRetryQueued {
				t.Fatalf("save rerun: %+v (%v)", out, err)
			}
			if saved, _, err := f.s.exactRun(f.run); err != nil || rulingForWorker(saved, saved.task("task")) != "Ruling of the operator, who ordered this review again:\nLog a verdict." {
				t.Fatalf("the rerun is not told the ruling: %v", err)
			}
			if action != "" {
				control := seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(), Action: action, RunID: f.run, TaskID: "task"}
				if _, err := f.s.ControlDAG(f.ctx, control); err != nil {
					t.Fatal(err)
				}
			}
			key := QueuedRetryKey{RunID: f.run, TaskID: cmd.TaskID, CommandID: cmd.CommandID}
			for i := 0; i < 2; i++ {
				if err := f.s.ExecuteQueuedRetry(f.ctx, key); err != nil {
					t.Fatal(err)
				}
			}
			run, _, err := f.s.exactRun(f.run)
			if err != nil {
				t.Fatal(err)
			}
			task := run.task(cmd.TaskID)
			if task.QueuedRetry != nil {
				t.Fatal("pending rerun was not consumed")
			}
			if action == "" {
				attempt := run.currentAttempt(task)
				if len(task.Attempts) != 2 || attempt.ID != out.AttemptID || attempt.Admission == nil || attempt.QueuedRetryCommandID != cmd.CommandID {
					t.Fatalf("rerun did not enroll exactly one attempt: %+v", task)
				}
			} else if len(task.Attempts) != 1 || task.Current != source.ID {
				t.Fatalf("rerun started after %s: %+v", action, task)
			}
		})
	}
}
