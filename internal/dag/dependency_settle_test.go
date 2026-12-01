package dag

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReconcileSettlesRejectedReviewerAndDependentsAfterCancellation(t *testing.T) {
	f := newRetryFixture(t)
	reviewerAttempt := &attemptDoc{ID: "review-attempt", Ordinal: 1, State: "completed",
		Verdict: &verdictDoc{Decision: "reject", Outcome: seam.DAGVerdictEscalating,
			ReviewedTaskID: "task", ReviewedAttemptID: "work-attempt"}}
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		work := r.task("task")
		work.State, work.Current = "cancelled", "work-attempt"
		work.Attempts = []*attemptDoc{{ID: "work-attempt", Ordinal: 1, State: "cancelled"}}
		r.task("after").State = "pending"
		r.Tasks = append(r.Tasks, &taskDoc{ID: "other-dependency", State: "cancelled"})
		r.Tasks = append(r.Tasks, &taskDoc{ID: "reviewer", Key: "reviewer", State: "pending",
			Current: reviewerAttempt.ID, Attempts: []*attemptDoc{reviewerAttempt}})
		r.Edges = append(r.Edges, edgeDoc{Parent: "other-dependency", Child: "reviewer"},
			edgeDoc{Parent: "task", Child: "reviewer"})
		refreshRunState(r)
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := f.s.commitReconciledSaved(f.ctx, f.run, nil); err != nil {
		t.Fatal(err)
	}
	run, _, err := f.s.exactRun(f.run)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []seam.OpaqueID{"reviewer", "after"} {
		if got := run.task(id); got.State != "cancelled" {
			t.Fatalf("%s state=%s reason=%q", id, got.State, got.Reason)
		}
	}
	if got := run.task("reviewer").Reason; got != "reviewed_task_cancelled" {
		t.Fatalf("reviewer cause=%q", got)
	}
	if got := run.task("after").Reason; got != "dependency_cancelled" {
		t.Fatalf("dependent cause=%q", got)
	}
	if run.State != "cancelled" {
		t.Fatalf("run state=%s, want cancelled", run.State)
	}
	log := f.logs.String()
	for _, evidence := range []string{
		"unit_kind=dag.attempt.transition", "fields.transition=dependency_settled",
		"fields.receipt=true", "fields.run_id=" + string(f.run), "fields.task_id=reviewer",
		"fields.cause=reviewed_task_cancelled", "cause.type=reviewed_task_cancelled",
	} {
		if !strings.Contains(log, evidence) {
			t.Errorf("INFO settlement receipt lacks %q: %s", evidence, log)
		}
	}
}

func TestRejectStillOrdersEscalationUntilDependencyIsTerminal(t *testing.T) {
	one := 1
	workAttempt := &attemptDoc{ID: "work-attempt", State: "completed", Level: &one}
	work := &taskDoc{ID: "work", State: "completed", Current: workAttempt.ID, Attempts: []*attemptDoc{workAttempt}}
	reviewerAttempt := &attemptDoc{ID: "review-attempt", State: "completed",
		Verdict: &verdictDoc{Decision: "reject", Reasons: "needs work", ReviewedTaskID: work.ID, ReviewedAttemptID: workAttempt.ID}}
	reviewer := &taskDoc{ID: "reviewer", State: "completed", Current: reviewerAttempt.ID, Spec: seam.DAGTaskSpec{Reviews: "work"}, Attempts: []*attemptDoc{reviewerAttempt}}
	work.Binding.RouteModel = &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{PoolID: "pool"}}
	run := &runDoc{Tasks: []*taskDoc{work, reviewer}}
	s := &Store{}
	if !s.settleVerdicts(&transitions{}, run) {
		t.Fatal("reject did not order escalation")
	}
	if settleImpossibleDependents(&transitions{}, run) || work.State != "pending" || reviewer.State != "pending" ||
		work.Pending == nil || work.Reason != reasonEscalating {
		t.Fatalf("live escalation changed: work=%+v reviewer=%+v", work, reviewer)
	}
}

func TestReconcileSettlesPendingDependentAfterFailure(t *testing.T) {
	failed := &taskDoc{ID: "failed", State: "failed", Current: "failed-attempt",
		Attempts: []*attemptDoc{{ID: "failed-attempt", State: "failed"}}}
	child := &taskDoc{ID: "child", State: "pending"}
	run := &runDoc{State: "running", Tasks: []*taskDoc{failed, child},
		Edges: []edgeDoc{{Parent: failed.ID, Child: child.ID}}}
	if !settleImpossibleDependents(&transitions{}, run) || !refreshRunState(run) {
		t.Fatal("failed dependency did not settle")
	}
	if child.State != "cancelled" || child.Reason != "dependency_failed" || run.State != "failed" {
		t.Fatalf("child=%+v run_state=%s", child, run.State)
	}
}

func TestCancelledEscalationReviewerRemainsEligibleForAdvance(t *testing.T) {
	reviewer := &taskDoc{State: "cancelled", Reason: "reviewed_task_cancelled"}
	if !awaitingEscalationAdvance(reviewer) {
		t.Fatal("settled reviewer is not eligible after its reviewed task is retried")
	}
}

func TestRetryQueuedBeforeDependencySettlementIsPreserved(t *testing.T) {
	f := newRetryFixture(t)
	source := &attemptDoc{ID: "cancelled-source", Ordinal: 1, State: "cancelled",
		ConfigRevision: f.auth.Current().Revision, CreatedAt: now()}
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		task := r.task("task")
		task.State, task.Current, task.Attempts = "cancelled", source.ID, []*attemptDoc{source}
		r.task("after").State = "pending"
		refreshRunState(r)
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cmd := seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionRetry,
		RunID: f.run, TaskID: "task"}
	out, err := f.s.QueuePlainRetry(f.ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.commitReconciledSaved(f.ctx, f.run, nil); err != nil {
		t.Fatal(err)
	}
	key := QueuedRetryKey{RunID: f.run, TaskID: cmd.TaskID, CommandID: cmd.CommandID}
	if err := f.s.ExecuteQueuedRetry(f.ctx, key); err != nil {
		t.Fatal(err)
	}
	run, _, err := f.s.exactRun(f.run)
	if err != nil {
		t.Fatal(err)
	}
	if run.task("task").Current != out.AttemptID || run.task("after").State != "pending" {
		t.Fatalf("retry was lost or dependent settled early: task=%+v after=%+v", run.task("task"), run.task("after"))
	}
}

func TestCancelPendingTaskBlockedByFailedDependency(t *testing.T) {
	f := newRetryFixture(t)
	source := &attemptDoc{ID: "failed-source", Ordinal: 1, State: "failed",
		ConfigRevision: f.auth.Current().Revision, CreatedAt: now()}
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		task := r.task("task")
		task.State, task.Current, task.Attempts = "failed", source.ID, []*attemptDoc{source}
		r.task("after").State = "pending"
		refreshRunState(r)
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cmd := seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionCancel,
		RunID: f.run, TaskID: "after"}
	out, err := f.s.ControlDAG(f.ctx, cmd)
	if err != nil || out.Disposition != "cancelled" {
		t.Fatalf("cancel blocked pending task: %+v (%v)", out, err)
	}
	run, _, err := f.s.exactRun(f.run)
	if err != nil {
		t.Fatal(err)
	}
	if task := run.task("after"); task.State != "cancelled" || task.Reason != "operator_cancelled_blocked_dependency" {
		t.Fatalf("pending task after cancel: %+v", task)
	}
}
