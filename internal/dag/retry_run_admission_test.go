package dag

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRetryWhileAnotherRunIsAdmitting(t *testing.T) {
	f := newRetryFixture(t)
	old, _ := f.admit("task")
	f.restartInterrupted(old)
	target, err := f.state()
	if err != nil {
		t.Fatal(err)
	}

	member := target.task("task").Binding.RouteModel.RouteModelIntent
	pool := routing.Pool{ID: "test-pool", Name: "test pool", Members: []routing.Member{{Route: member, Level: routing.LevelPtr(0)}}}
	poolBinding := dagSelection{RouteModel: &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{PoolID: pool.ID}}}
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		r.task("task").Binding = poolBinding
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	siblingID := seam.NewOpaqueID()
	siblingTask := &taskDoc{ID: "task", Key: "task", State: "ready", Spec: target.task("task").Spec, Binding: poolBinding}
	if err := f.s.insert(&runDoc{RunID: siblingID, Principal: target.Principal, Parent: target.Parent, ParentBinding: target.ParentBinding,
		State: "running", CreatedAt: now(), Tasks: []*taskDoc{siblingTask}}); err != nil {
		t.Fatal(err)
	}
	siblingBefore, err := f.s.copyRun(siblingID)
	if err != nil {
		t.Fatal(err)
	}
	producer, _, err := f.s.OpenWorkProducer(f.ctx, f.ctx, siblingID)
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: "independent-retry", Action: seam.DAGActionRetry, RunID: f.run, TaskID: "task"}
	var out seam.DAGMutation
	var calls int
	f.s.pools = reenterAdmissionPool{pool: pool, call: func(ctx context.Context) {
		calls++
		switch calls {
		case 1:
			// This callback is inside the sibling's actual admission, before
			// reservation. It cannot return until the target Retry finishes.
			out, err = f.s.ControlDAG(ctx, cmd)
			if err != nil || out.Disposition != "retried" || out.AttemptID == old {
				t.Fatalf("target retry during sibling admission: %+v %v", out, err)
			}
			if saved, err := f.s.copyRun(siblingID); err != nil || !reflect.DeepEqual(saved, siblingBefore) {
				t.Fatalf("retry changed the admitting sibling run: %+v %v", saved, err)
			}
		case 2:
			// The target is in planning. Verify its durable intent already
			// exists and a different command cannot start another admission.
			req := retryReplayRequest(t, cmd)
			_, record, found, err := f.h.Jobs.FindDAGReplay(ctx, req)
			if err != nil || !found || record.Phase != "intent" {
				t.Fatalf("target retry intent before admission: %+v %v", record, err)
			}
			competing := cmd
			competing.CommandID = "competing-retry"
			if _, err := f.s.ControlDAG(ctx, competing); !taskAdmissionBusy(err) {
				t.Fatalf("competing retry was not refused by the run owner: %v", err)
			}
			_, record, found, err = f.h.Jobs.FindDAGReplay(ctx, retryReplayRequest(t, competing))
			if err != nil || !found || record.Phase != "not_started" {
				t.Fatalf("competing command did not retain its no-effect disposition: %+v %v", record, err)
			}
		default:
			t.Fatal("unexpected additional admission")
		}
	}}
	siblingAttempt, err := f.s.admitTask(f.ctx, producer, siblingID, "task", false)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := f.s.ControlDAG(f.ctx, cmd)
	if err != nil || !reflect.DeepEqual(repeated, out) {
		t.Fatalf("repeat did not replay the target receipt: %+v %v", repeated, err)
	}
	saved, err := f.state()
	if err != nil {
		t.Fatal(err)
	}
	sibling, err := f.s.copyRun(siblingID)
	if err != nil {
		t.Fatal(err)
	}
	task, other, after := saved.task("task"), sibling.task("task"), saved.task("after")
	if calls != 2 || len(task.Attempts) != 2 || task.Attempts[0].ID != old || task.Current != out.AttemptID || task.State != "pending" ||
		len(other.Attempts) != 1 || other.Current != siblingAttempt.AttemptID || other.State != "pending" ||
		!reflect.DeepEqual(after, target.task("after")) {
		t.Fatalf("unexpected attempts: target=%+v sibling=%+v dependent=%+v", task, other, after)
	}
	t.Logf("target %s/task replaced %s with %s (%d attempts), competing command not_started; sibling %s/task stayed ready until its own admission of %s (%d attempt); target dependent %s had %d attempts",
		f.run, old, task.Current, len(task.Attempts), siblingID, other.Current, len(other.Attempts), after.State, len(after.Attempts))
}

func TestRetryRequiresReadableReplayIntent(t *testing.T) {
	f := newRetryFixture(t)
	old, _ := f.admit("task")
	f.restartInterrupted(old)
	cmd := seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: "unreadable-retry", Action: seam.DAGActionRetry, RunID: f.run, TaskID: "task"}
	var begin jobfiles.DAGReplayBegin
	if err := f.h.Jobs.BeginDAGReplay(f.ctx, retryReplayRequest(t, cmd), &begin); err != nil || !begin.Created {
		t.Fatalf("retain original intent: %+v %v", begin, err)
	}
	damaged := begin.Job
	damaged.Body = []byte(`{}`)
	// Model a readable job envelope with a corrupt command record on disk.
	if err := f.h.Files.WriteJSON(jobfiles.KindFolder(damaged.Kind)+"/"+damaged.ID+".json", damaged); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.ControlDAG(f.ctx, cmd); !errors.Is(err, jobfiles.ErrDAGReplayUnconfirmed) || refusalCause(err) != "replay_history_unreadable" {
		t.Fatalf("unreadable intent did not return its storage cause: %v", err)
	}
	run, err := f.state()
	if err != nil {
		t.Fatal(err)
	}
	task := run.task("task")
	if task.Current != old || task.State != "interrupted" || len(task.Attempts) != 1 {
		t.Fatalf("retry with unreadable history changed target: %+v", task)
	}
	t.Logf("unreadable intent retained exact interrupted attempt %s (%d attempt)", task.Current, len(task.Attempts))
}

func retryReplayRequest(t *testing.T, cmd seam.DAGTaskCommand) jobfiles.DAGReplayRequest {
	t.Helper()
	request, err := canonicalDAGControlRequest(cmd)
	if err != nil {
		t.Fatal(err)
	}
	return jobfiles.DAGReplayRequest{PrincipalID: string(cmd.Endpoint.PrincipalID), CommandID: string(cmd.CommandID),
		Operation: string(cmd.Action), RunID: string(cmd.RunID), CanonicalRequest: request}
}
