package dag

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The reviewed task completed its second attempt, but its reviewer cannot run
// again. Exercise advancement, the public projection, and both offered rulings.
func TestReviewerAttemptBoundHoldOffersWorkingRulings(t *testing.T) {
	for _, action := range []seam.DAGTaskAction{seam.DAGActionAcceptAnyway, seam.DAGActionCancelTask} {
		t.Run(string(action), func(t *testing.T) {
			f := newRetryFixture(t)
			if err := f.s.mutate(f.run, func(r *runDoc) error {
				work := r.task("task")
				work.State, work.Reason, work.Current = "completed", "", "new-work"
				work.Attempts = []*attemptDoc{
					{ID: "old-work", State: "completed", ConfigRevision: f.auth.Current().Revision, CreatedAt: now()},
					{ID: "new-work", State: "completed", ConfigRevision: f.auth.Current().Revision, CreatedAt: now(), Results: []resultDoc{{ResultID: "result", Outcome: string(seam.OutcomeCompleted)}}},
				}
				reviewer := &taskDoc{ID: "reviewer", Key: "reviewer", Spec: seam.DAGTaskSpec{Key: "reviewer", Reviews: "task"}, State: "pending", Reason: reasonEscalating, Current: "review-last"}
				for i := 1; i < maxAttempts; i++ {
					reviewer.Attempts = append(reviewer.Attempts, &attemptDoc{ID: seam.NewOpaqueID(), State: "completed", ConfigRevision: f.auth.Current().Revision, CreatedAt: now()})
				}
				reviewer.Attempts = append(reviewer.Attempts, &attemptDoc{ID: "review-last", State: "completed", ConfigRevision: f.auth.Current().Revision, CreatedAt: now(), Verdict: &verdictDoc{Decision: seam.DAGVerdictReject, Reasons: "needs evidence", Outcome: seam.DAGVerdictEscalating, ReviewedTaskID: work.ID, ReviewedAttemptID: "old-work"}})
				r.Tasks = append(r.Tasks, reviewer)
				refreshRunState(r)
				r.touch()
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := f.s.advanceReviews(f.ctx, nil, f.run); err != nil {
				t.Fatalf("advance: %v", err)
			}
			view, err := f.s.QueryDAG(f.ctx, seam.DAGQuery{Endpoint: f.endpoint, RunID: f.run})
			if err != nil {
				t.Fatalf("query: %v", err)
			}
			var hold *seam.DAGReviewHold
			for _, task := range view.Run.Tasks {
				if task.TaskID == "task" {
					hold = task.ReviewHold
				}
			}
			if hold == nil || hold.Cause != causeAttemptBound || hold.Attempts != 2 || len(hold.RetryChoices) != 0 || !reflect.DeepEqual(hold.Actions, []seam.DAGTaskAction{seam.DAGActionAcceptAnyway, seam.DAGActionCancelTask}) || !strings.Contains(hold.Summary, "reviewer has used all 8 attempts") {
				t.Fatalf("reviewer at limit must offer only working rulings, preserving reviewed attempt count: %+v", hold)
			}
			saved, _, err := f.s.exactRun(f.run)
			if err != nil {
				t.Fatal(err)
			}
			if len(saved.task("task").Attempts) != 2 || len(saved.task("reviewer").Attempts) != maxAttempts {
				t.Fatalf("attempts changed: work=%d reviewer=%d", len(saved.task("task").Attempts), len(saved.task("reviewer").Attempts))
			}
			for _, fromAgent := range []bool{false, true} {
				staleRetry := seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(),
					RunID: f.run, TaskID: "task", ExpectedAttemptID: "new-work", Action: seam.DAGActionRetryAt, RetryChoice: "pinned", FromAgent: fromAgent}
				control := f.s.ControlDAG
				if fromAgent {
					staleRetry.Actor = &seam.LiveControlActor{OperationID: "op-parent", ToolCallID: "call", StandingAgentID: f.parent.StandingAgentID}
					// The fixture supplies accepted caller identity at the ruling layer,
					// not a live operation for the public replay entry point.
					control = f.s.reviewHoldControl
				}
				retry, err := control(f.ctx, staleRetry)
				if typedCause(err) != causeAttemptBound || retry.Disposition != "" {
					t.Fatalf("stale retry must be refused without reporting success: fromAgent=%t disposition=%q err=%v", fromAgent, retry.Disposition, err)
				}
			}
			if !strings.Contains(f.logs.String(), "task_id=reviewer action=retry_at attempts=8 max_attempts=8 cause=attempt_bound") {
				t.Fatal("retry refusal did not identify the reviewer as the task at the bound")
			}

			afterRetry, _, err := f.s.exactRun(f.run)
			if err != nil {
				t.Fatal(err)
			}
			if afterRetry.Revision != saved.Revision || !reflect.DeepEqual(afterRetry.task("task"), saved.task("task")) ||
				!reflect.DeepEqual(afterRetry.task("reviewer"), saved.task("reviewer")) {
				t.Fatal("refused retry changed the run or either task")
			}

			out, err := f.s.ControlDAG(f.ctx, seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(), RunID: f.run, TaskID: "task", Action: action})
			if err != nil {
				t.Fatalf("%s: %+v %v", action, out, err)
			}
			saved, _, err = f.s.exactRun(f.run)
			if err != nil {
				t.Fatal(err)
			}
			want := "completed"
			if action == seam.DAGActionCancelTask {
				want = "cancelled"
			}
			if saved.task("task").State != want || saved.task("reviewer").State != want {
				t.Fatalf("%s: work=%s reviewer=%s", action, saved.task("task").State, saved.task("reviewer").State)
			}
		})
	}
}
