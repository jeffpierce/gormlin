package dag

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A task whose attempt was cut off when Gormlin closed holds its run. The
// person, or the agent that started the run, starts it again with one retry:
// a new attempt is admitted and the run no longer waits. Any other agent is
// refused, and an attempt that still runs is never raced.
func TestInterruptedTaskIsRetriedDirectly(t *testing.T) {
	f := newRetryFixture(t)
	first, origin := f.admit("task")

	// A live attempt is not retried: it has no outcome yet.
	if _, err := f.retry("task", first, ""); refusalCause(err) != "retry_source" {
		t.Fatalf("a running attempt must not be retried: %v", err)
	}

	f.restartInterrupted(first)
	run, err := f.state()
	if err != nil {
		t.Fatal(err)
	}
	if run.State != "held" || run.task("task").State != "interrupted" {
		t.Fatalf("an interrupted attempt must hold its run: run %s, task %s", run.State, run.task("task").State)
	}

	if _, err = f.retry("task", first, "op-other"); refusalCause(err) != "retry_not_parent" {
		t.Fatalf("an agent that did not start the run must be refused: %v", err)
	}

	// The interrupted outcome is in place, but its child job runs again: the
	// retry waits for it rather than racing it.
	job, err := f.h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	job.State = jobfiles.StateRunning
	if err = f.h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	if _, err = f.retry("task", first, "op-parent"); refusalCause(err) != "retry_attempt_live" {
		t.Fatalf("a child that runs again must not be raced: %v", err)
	}
	job.State = jobfiles.StateInterrupted
	if err = f.h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}

	out, err := f.retry("task", first, "op-parent")
	if err != nil || out.Disposition != "retried" || out.AttemptID == "" || out.AttemptID == first {
		t.Fatalf("the parent agent's retry of an interrupted task: %+v %v", out, err)
	}
	if run, err = f.state(); err != nil {
		t.Fatal(err)
	}
	task := run.task("task")
	if run.State == "held" || len(task.Attempts) != 2 || task.Current != out.AttemptID || task.State != "pending" {
		t.Fatalf("the retry must admit a new attempt and release the run: run %s, task %s, attempts %d", run.State, task.State, len(task.Attempts))
	}
	ruling := task.Attempts[1].Operator
	if ruling == nil || ruling.Actor != rulerParentAgent || !strings.Contains(ruling.Reason, "outcome is unknown") {
		t.Fatalf("the new attempt must record who accepted the unknown outcome: %+v", ruling)
	}
	if !hasLog(run, "retry_acknowledged", out.AttemptID) {
		t.Fatalf("the run log must record the acknowledged retry: %+v", run.Logs)
	}
}

// A Stop ends what runs; it does not forbid starting the work again. A stopped
// run starts nothing by itself, but the person's retry of a task the Stop
// cancelled reopens it in the same write that admits the new attempt.
func TestRetryReopensStoppedRun(t *testing.T) {
	f := newRetryFixture(t)
	first, _ := f.admit("task")
	f.restartInterrupted(first)
	if _, err := f.s.stopRun(f.ctx, seam.DAGTaskCommand{RunID: f.run, CommandID: "stop", ExpectedRunRevision: 1}); err != nil {
		t.Fatal(err)
	}
	run, err := f.state()
	if err != nil {
		t.Fatal(err)
	}
	if !run.StopRequested || run.State != "cancelled" || run.task("task").Reason != reasonStoppedAfterInterruption || run.task("after").Reason != reasonStoppedBeforeAdmission {
		t.Fatalf("the Stop must cancel the interrupted task and the one never started: %s %+v %+v", run.State, run.task("task"), run.task("after"))
	}

	if n, err := f.s.Advance(f.ctx, f.run, 2); err != nil || n != 0 {
		t.Fatalf("a stopped run must start nothing by itself: %d %v", n, err)
	}
	if _, err = f.s.admitTask(f.ctx, f.producer(), f.run, "after", true); refusalCause(err) != "run_stop_requested" {
		t.Fatalf("an admission without an explicit retry must keep the Stop: %v", err)
	}
	if _, err = f.retry("task", first, "op-other"); refusalCause(err) != "run_stop_requested" {
		t.Fatalf("an agent that did not start the run must not reopen it: %v", err)
	}

	f.logs.Reset()
	out, err := f.retry("task", first, "")
	if err != nil || out.Disposition != "retried" {
		t.Fatalf("the person's retry of a stopped run's task: %+v %v", out, err)
	}
	if run, err = f.state(); err != nil {
		t.Fatal(err)
	}
	if run.StopRequested || run.State == "cancelled" || run.task("task").Current != out.AttemptID || run.task("after").State != "pending" {
		t.Fatalf("the retry must clear the Stop, admit the attempt and put back the task never started: stop %v, run %s, task %+v, after %+v",
			run.StopRequested, run.State, run.task("task"), run.task("after"))
	}
	if !hasLog(run, "run_stop_requested", "") || !hasLog(run, "run_reopened", "") {
		t.Fatalf("the run log must show the Stop and the reopening: %+v", run.Logs)
	}
	if line := f.logs.String(); !strings.Contains(line, "DAG run reopened by retry") || !strings.Contains(line, "retried_by=operator") || !strings.Contains(line, "receipt=true") {
		t.Fatalf("reopen receipt line:\n%s", line)
	}
}

// A Stop still waiting on a live attempt is not raced: that task's retry is
// refused until its attempt ends.
func TestRetryWaitsForStoppingAttempt(t *testing.T) {
	f := newRetryFixture(t)
	first, _ := f.admit("task")
	if _, err := f.s.stopRun(f.ctx, seam.DAGTaskCommand{RunID: f.run, CommandID: "stop", ExpectedRunRevision: 1}); err != nil {
		t.Fatal(err)
	}
	_, err := f.retry("task", first, "")
	if refusalCause(err) != "retry_attempt_live" || !strings.Contains(err.Error(), "still running and was asked to stop") {
		t.Fatalf("a retry during a pending Stop of a live attempt: %v", err)
	}
	run, err := f.state()
	if err != nil {
		t.Fatal(err)
	}
	if !run.StopRequested || len(run.task("task").Attempts) != 1 {
		t.Fatalf("the refused retry must change nothing: stop %v, attempts %d", run.StopRequested, len(run.task("task").Attempts))
	}
}

func hasLog(r *runDoc, event string, attempt seam.OpaqueID) bool {
	for _, l := range r.Logs {
		if l.Event == event && (attempt == "" || l.AttemptID == string(attempt)) {
			return true
		}
	}
	return false
}
