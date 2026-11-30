package dag

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func stopSettleTask(id, state string, attempt *attemptDoc) *taskDoc {
	t := &taskDoc{ID: seam.OpaqueID(id), Key: id, State: state}
	if attempt != nil {
		t.Current, t.Attempts = attempt.ID, []*attemptDoc{attempt}
	}
	return t
}

func stopSettleAttempt(id, state string, results ...string) *attemptDoc {
	a := &attemptDoc{ID: seam.OpaqueID(id), State: state, WorkOriginID: seam.OpaqueID("origin-" + id), ConfigRevision: 1}
	for i, outcome := range results {
		a.Results = append(a.Results, resultDoc{ResultID: seam.OpaqueID(id + "-result"), Sequence: int64(i + 1), Outcome: outcome})
	}
	return a
}

// A done task, a task held with nothing running (its turn ended held) and a
// task never reached, plus optionally one live task.
func stopSettleStore(t *testing.T, live bool) (*Store, *homes.Homes) {
	t.Helper()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tasks := []*taskDoc{
		stopSettleTask("done", "completed", stopSettleAttempt("a-done", "completed", "completed")),
		stopSettleTask("held", "held", stopSettleAttempt("a-held", "held", "held")),
		stopSettleTask("later", "pending", nil),
	}
	if live {
		tasks = append(tasks, stopSettleTask("work", "running", stopSettleAttempt("a-work", "running")))
	}
	run := &runDoc{RunID: "run", Title: "stop settle", CreatedAt: now(), Tasks: tasks, Edges: []edgeDoc{{Parent: "held", Child: "later"}}}
	refreshRunState(run)
	s := &Store{homes: h, log: slog.Default()}
	if err = s.persist(run); err != nil {
		t.Fatal(err)
	}
	return s, h
}

func stopSettleRead(t *testing.T, s *Store, h *homes.Homes) (*runDoc, string) {
	t.Helper()
	var run *runDoc
	if err := s.read("run", func(r *runDoc) error { run = r; return nil }); err != nil {
		t.Fatal(err)
	}
	job, err := h.Jobs.Read("run")
	if err != nil {
		t.Fatal(err)
	}
	return run, job.State
}

func TestStopSettlesTasksWithNoLiveAttempt(t *testing.T) {
	ctx := context.Background()

	s, h := stopSettleStore(t, false)
	if _, err := s.stopRun(ctx, seam.DAGTaskCommand{RunID: "run", CommandID: "stop"}); err != nil {
		t.Fatal(err)
	}
	run, envelope := stopSettleRead(t, s, h)
	if run.State != "cancelled" || envelope != jobfiles.StateCancelled {
		t.Fatalf("a Stop with no live attempt left must end the run: run %q, envelope %q", run.State, envelope)
	}
	if held := run.task("held"); held.State != "cancelled" || held.Reason != reasonStoppedWhileHeld || held.Attempts[0].State != "held" || held.Attempts[0].CancelRequested {
		t.Fatalf("the held task must be cancelled at the Stop with no cancel sent and its held result kept: %+v %+v", held, held.Attempts[0])
	}
	if later := run.task("later"); later.State != "cancelled" || later.Reason != reasonStoppedBeforeAdmission {
		t.Fatalf("a task never reached must be cancelled at the Stop: %+v", later)
	}
	if len(run.Cancels) != 0 {
		t.Fatalf("no attempt had work to cancel: %+v", run.Cancels)
	}

	s, h = stopSettleStore(t, true)
	if _, err := s.stopRun(ctx, seam.DAGTaskCommand{RunID: "run", CommandID: "stop"}); err != nil {
		t.Fatal(err)
	}
	run, envelope = stopSettleRead(t, s, h)
	if run.State != "running" || envelope != jobfiles.StateRunning || run.task("held").State != "cancelled" {
		t.Fatalf("a live attempt keeps the run stopping, never held: run %q, envelope %q, held task %q", run.State, envelope, run.task("held").State)
	}
	if work := run.task("work"); work.State != "running" || !work.Attempts[0].CancelRequested || len(run.Cancels) != 1 || run.Cancels[0].AttemptID != "a-work" {
		t.Fatalf("only the live attempt gets a cancel: %+v %+v", work, run.Cancels)
	}
	ended := observed{task: "work", attempt: "a-work", latest: seam.ChildResultObservation{ResultID: "a-work-result", Outcome: seam.OutcomeCancelled}}
	if err := s.commitReconciled(ctx, "run", []observed{ended}); err != nil {
		t.Fatal(err)
	}
	if run, envelope = stopSettleRead(t, s, h); run.State != "cancelled" || envelope != jobfiles.StateCancelled {
		t.Fatalf("the run ends when its last live attempt reports: run %q, envelope %q", run.State, envelope)
	}

	s, h = stopSettleStore(t, false)
	out, err := s.recordCancel(StopDecision{command: seam.DAGTaskCommand{RunID: "run", TaskID: "held", ExpectedAttemptID: "a-held", CommandID: "cancel"}})
	if err != nil || out.Disposition != "cancelled" {
		t.Fatalf("a cancel of a held task settles it: %+v %v", out, err)
	}
	if err = s.commitReconciled(ctx, "run", []observed{{task: "held", attempt: "a-held"}}); err != nil {
		t.Fatal(err)
	}
	run, _ = stopSettleRead(t, s, h)
	if held := run.task("held"); held.State != "cancelled" || held.Reason != reasonCancelledWhileHeld || len(run.Cancels) != 0 {
		t.Fatalf("the cancelled held task must stay cancelled after its held result is read again: %+v %+v", held, run.Cancels)
	}
	// A repeat is a success, not a refusal: the task is already over.
	if again, err := s.recordCancel(StopDecision{command: seam.DAGTaskCommand{RunID: "run", TaskID: "held", ExpectedAttemptID: "a-held", CommandID: "again"}}); err != nil || again.Disposition != "already_terminal" {
		t.Fatalf("a second cancel of a cancelled task must succeed as already_terminal: %+v %v", again, err)
	}
}
