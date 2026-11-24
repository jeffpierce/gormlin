package dag

import (
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// overloaded is Anthropic's mid-stream overloaded_error exactly as the adapter
// types it (provider/anthropic midStreamFailure).
func overloaded() *seam.TypedError {
	return &seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Retryability: seam.RetrySafeAfterBackoff,
		Fallback: seam.FallbackNotApplicable, Resumption: seam.ResumptionManual, Presentation: seam.PresentationTransient,
		Message:         "Anthropic was overloaded and stopped this reply partway (overloaded_error).",
		UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.messages", Type: "overloaded_error", Reason: "overloaded"}}
}

func badRequest() *seam.TypedError {
	return &seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Retryability: seam.RetryExplicitPolicyOnly,
		Fallback: seam.FallbackNotApplicable, Resumption: seam.ResumptionManual, Presentation: seam.PresentationUserAction,
		Message: "rejected", UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.messages", Type: "invalid_request_error"}}
}

// transientFixture is a retry fixture with a clock the test moves.
type transientFixture struct {
	*retryFixture
	clock time.Time
	seq   int
}

func newTransientFixture(t *testing.T) *transientFixture {
	t.Helper()
	f := &transientFixture{retryFixture: newRetryFixture(t), clock: time.Date(2026, 11, 23, 1, 41, 0, 0, time.UTC)}
	prev := transientClock
	transientClock = func() time.Time { return f.clock }
	t.Cleanup(func() { transientClock = prev })
	return f
}

// result ends the task's current attempt with the given outcome and typed
// error, as the conversation side reports it, and reconciles the run. The
// attempt's child job ends too, so a retry may follow.
func (f *transientFixture) result(task seam.OpaqueID, outcome seam.Outcome, typedErr *seam.TypedError) seam.OpaqueID {
	f.t.Helper()
	var attempt, origin seam.OpaqueID
	if err := f.s.read(f.run, func(r *runDoc) error {
		a := r.currentAttempt(r.task(task))
		attempt, origin = a.ID, a.WorkOriginID
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
	job, err := f.h.Jobs.Read(string(origin))
	if err != nil {
		f.t.Fatal(err)
	}
	job.State = jobfiles.StateFailed
	if err = f.h.Jobs.Write(job); err != nil {
		f.t.Fatal(err)
	}
	f.seq++
	obs := seam.ChildResultObservation{ResultID: seam.OpaqueID("result-" + string(rune('a'+f.seq))), ReceiptID: "receipt", ResultSequence: int64(f.seq),
		Source: seam.ChildResultSource{Kind: "provider_result"}, Outcome: outcome, Error: typedErr, SourceObservedAt: f.clock}
	seen := []observed{{task: task, attempt: attempt, observations: []seam.ChildResultObservation{obs}, latest: obs}}
	if err = f.s.commitReconciled(f.ctx, f.run, seen); err != nil {
		f.t.Fatal(err)
	}
	return attempt
}

func (f *transientFixture) task(id seam.OpaqueID) (*runDoc, *taskDoc) {
	f.t.Helper()
	run, err := f.state()
	if err != nil {
		f.t.Fatal(err)
	}
	return run, run.task(id)
}

// A transient failure does not fail the task: it waits with its cause and next
// try, its run keeps running and its dependent stays pending. After the wait
// the host starts a fresh attempt, exactly as the person's Retry does, and when
// that attempt succeeds the dependent is ready.
func TestTransientFailureWaitsThenRetriesAndSucceeds(t *testing.T) {
	f := newTransientFixture(t)
	first, _ := f.admit("task")
	f.logs.Reset()
	f.result("task", seam.OutcomeFailed, overloaded())

	run, task := f.task("task")
	if task.State != "pending" || !strings.HasPrefix(task.Reason, reasonTransientWait+": ERR-PROVIDER-REJECTED: overloaded_error; retry 1 at ") || !task.waitingToRetry() {
		t.Fatalf("a transient failure must wait, not fail: state %s reason %q retry %+v", task.State, task.Reason, task.Retry)
	}
	if a := run.currentAttempt(task); a.State != "failed" || a.ID != first {
		t.Fatalf("the failed attempt keeps its outcome: %+v", a)
	}
	if run.State != "running" || run.task("after").State != "pending" {
		t.Fatalf("a run waiting on a transient retry is running and its dependent pending: run %s, after %s", run.State, run.task("after").State)
	}
	line := f.logs.String()
	for _, want := range []string{"level=WARN", "DAG task waiting to retry after a transient provider failure", "run_id=" + string(f.run), "task_id=task", "cause=\"ERR-PROVIDER-REJECTED: overloaded_error\"", "attempt=1", "next_try_in=30s"} {
		if !strings.Contains(line, want) {
			t.Fatalf("waiting WARN lacks %q:\n%s", want, line)
		}
	}
	if n := strings.Count(line, "level=WARN"); n != 1 {
		t.Fatalf("one WARN when the task starts waiting, got %d:\n%s", n, line)
	}

	// Before the wait is over nothing starts, however often the executor passes.
	f.clock = f.clock.Add(29 * time.Second)
	if n, more, err := f.s.RetryTransientWaits(f.ctx, f.run, 2); n != 0 || more || err != nil {
		t.Fatalf("no retry before the wait is over: %d %v %v", n, more, err)
	}
	if n, err := f.s.Advance(f.ctx, f.run, 2); err != nil || n != 0 {
		t.Fatalf("the dependent must not start behind a waiting task: %d %v", n, err)
	}
	if _, after := f.task("after"); after.State != "pending" || len(after.Attempts) != 0 {
		t.Fatalf("dependent changed while its predecessor waits: %+v", after)
	}

	f.clock = f.clock.Add(2 * time.Second)
	f.logs.Reset()
	n, more, err := f.s.RetryTransientWaits(f.ctx, f.run, 2)
	if n != 1 || more || err != nil {
		t.Fatalf("the wait is over, one retry starts: %d %v %v", n, more, err)
	}
	run, task = f.task("task")
	if len(task.Attempts) != 2 || task.Current == first || task.waitingToRetry() || task.Retry.Started != 1 || task.Retry.Waits != 1 {
		t.Fatalf("a fresh attempt replaces the failed one: attempts %d, retry %+v", len(task.Attempts), task.Retry)
	}
	if !hasLog(run, "transient_retry_started", task.Current) || !hasLog(run, "attempt_retried", task.Current) {
		t.Fatalf("run log must record the automatic retry: %+v", run.Logs)
	}
	if line = f.logs.String(); !strings.Contains(line, "level=INFO") || !strings.Contains(line, "DAG transient retry started") || !strings.Contains(line, "source_attempt_id="+string(first)) || strings.Contains(line, "level=WARN") {
		t.Fatalf("one INFO per automatic retry:\n%s", line)
	}
	if run.State != "running" {
		t.Fatalf("run state after the retry: %s", run.State)
	}

	f.result("task", seam.OutcomeCompleted, nil)
	run, task = f.task("task")
	if task.State != "completed" || run.task("after").State != "ready" {
		t.Fatalf("the retried attempt succeeded: task %s, dependent %s", task.State, run.task("after").State)
	}
}

// A failure that is not the provider being briefly unable fails the task at
// once, as before.
func TestNonTransientFailureFailsAtOnce(t *testing.T) {
	f := newTransientFixture(t)
	f.admit("task")
	f.result("task", seam.OutcomeFailed, badRequest())
	_, task := f.task("task")
	if task.State != "failed" || task.Retry != nil || !strings.Contains(task.Reason, "invalid_request_error") {
		t.Fatalf("a rejected request fails at once: %s %q %+v", task.State, task.Reason, task.Retry)
	}
	f.clock = f.clock.Add(time.Hour)
	if n, _, err := f.s.RetryTransientWaits(f.ctx, f.run, 2); n != 0 || err != nil {
		t.Fatalf("nothing waits, nothing retries: %d %v", n, err)
	}
}

// The person's Cancel during the wait cancels the task at once, and nothing
// starts it afterwards.
func TestCancelDuringTransientWait(t *testing.T) {
	f := newTransientFixture(t)
	f.admit("task")
	f.result("task", seam.OutcomeFailed, overloaded())
	out, err := f.s.recordCancel(StopDecision{command: seam.DAGTaskCommand{CommandID: seam.NewOpaqueID(), Action: "cancel", RunID: f.run, TaskID: "task"}})
	if err != nil || out.Disposition != "cancelled" {
		t.Fatalf("cancel during the wait: %+v %v", out, err)
	}
	_, task := f.task("task")
	if task.State != "cancelled" || task.Reason != reasonCancelledWhileWaiting || task.waitingToRetry() {
		t.Fatalf("the task is cancelled and no longer waits: %s %q %+v", task.State, task.Reason, task.Retry)
	}
	f.clock = f.clock.Add(time.Hour)
	if n, _, err := f.s.RetryTransientWaits(f.ctx, f.run, 2); n != 0 || err != nil {
		t.Fatalf("a cancelled task is never started again: %d %v", n, err)
	}
}

// Stop during the wait ends the run's waiting task too, and the host never
// reopens a stopped run by itself.
func TestStopDuringTransientWait(t *testing.T) {
	f := newTransientFixture(t)
	f.admit("task")
	f.result("task", seam.OutcomeFailed, overloaded())
	if _, err := f.s.stopRun(f.ctx, seam.DAGTaskCommand{RunID: f.run, CommandID: "stop"}); err != nil {
		t.Fatal(err)
	}
	run, task := f.task("task")
	if task.State != "cancelled" || !run.StopRequested {
		t.Fatalf("Stop cancels the waiting task: %s stop %v", task.State, run.StopRequested)
	}
	f.clock = f.clock.Add(time.Hour)
	if n, _, err := f.s.RetryTransientWaits(f.ctx, f.run, 2); n != 0 || err != nil {
		t.Fatalf("a stopped run starts nothing by itself: %d %v", n, err)
	}
}

// The person's Retry during the wait starts the task at once and begins a
// fresh budget.
func TestRetryDuringTransientWaitOverridesIt(t *testing.T) {
	f := newTransientFixture(t)
	first, _ := f.admit("task")
	f.result("task", seam.OutcomeFailed, overloaded())
	out, err := f.retry("task", first, "")
	if err != nil || out.Disposition != "retried" {
		t.Fatalf("the person's retry during the wait: %+v %v", out, err)
	}
	_, task := f.task("task")
	if task.Current != out.AttemptID || task.Retry != nil {
		t.Fatalf("the person's retry starts a fresh budget: %+v", task.Retry)
	}
	f.clock = f.clock.Add(time.Hour)
	if n, _, err := f.s.RetryTransientWaits(f.ctx, f.run, 2); n != 0 || err != nil {
		t.Fatalf("the overridden wait starts nothing: %d %v", n, err)
	}
}

// Failing again and again, the task waits 30 s, 1 m, 2 m, 5 m, 10 m, then every
// 10 m until the waits add up to 2 h; then it fails with its last cause, with
// one WARN, and the attempt bound does not stop the retries before that.
func TestTransientRetryGivesUpAtTheBudget(t *testing.T) {
	f := newTransientFixture(t)
	f.admit("task")
	var delays []time.Duration
	f.result("task", seam.OutcomeFailed, overloaded())
	for range 40 {
		_, task := f.task("task")
		if !task.waitingToRetry() {
			break
		}
		at := parseTime(task.Retry.NextAt)
		delays = append(delays, at.Sub(f.clock))
		f.clock = at
		if n, _, err := f.s.RetryTransientWaits(f.ctx, f.run, 2); n != 1 || err != nil {
			t.Fatalf("retry %d: %d %v", len(delays), n, err)
		}
		f.result("task", seam.OutcomeFailed, overloaded())
	}
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}
	for len(want) < 15 {
		want = append(want, 10*time.Minute)
	}
	if len(delays) != len(want) {
		t.Fatalf("waits %v, want %v", delays, want)
	}
	for i := range want {
		if delays[i] != want[i] {
			t.Fatalf("wait %d is %s, want %s", i+1, delays[i], want[i])
		}
	}
	run, task := f.task("task")
	if task.State != "failed" || task.Reason != "ERR-PROVIDER-REJECTED: overloaded_error" || task.waitingToRetry() || len(task.Attempts) != 16 {
		t.Fatalf("after the budget the task fails with its last cause: %s %q attempts %d", task.State, task.Reason, len(task.Attempts))
	}
	if !hasLog(run, "transient_retry_gave_up", "") || run.State != "held" {
		t.Fatalf("the run log must show the give-up; run %s", run.State)
	}
	if n := strings.Count(f.logs.String(), "DAG transient retry gave up"); n != 1 {
		t.Fatalf("one WARN when it gives up, got %d", n)
	}
	if n := strings.Count(f.logs.String(), "DAG task waiting to retry after a transient provider failure"); n != 1 {
		t.Fatalf("one WARN when the task starts waiting, got %d", n)
	}
}
