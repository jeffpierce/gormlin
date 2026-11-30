package dag

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReview398TaskNoteDuringPlanning(t *testing.T) {
	f := newRetryFixture(t)
	release, err := f.s.tryRunAdmission(f.ctx, f.run, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cmd := seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: "note-during-plan", RunID: f.run, TaskID: "task", Action: seam.DAGActionTaskNote, Reason: "include this in the child input"}
	_, err = f.s.ControlDAG(f.ctx, cmd)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "admission_busy" {
		t.Fatalf("task_note during admission should be refused with typed cause, got %v", err)
	}
	if err = f.s.read(f.run, func(r *runDoc) error {
		if r.task("task").PendingNote != nil {
			t.Fatal("refused task_note was acknowledged")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReview398AutomaticRereview(t *testing.T) {
	f := newRetryFixture(t)
	run, _, err := f.s.exactRun(f.run)
	if err != nil {
		t.Fatal(err)
	}
	reviewer := run.task("task")
	reviewer.Spec.Reviews = "builder"
	reviewer.Current, reviewer.State = "review-a1", "completed"
	reviewer.Attempts = []*attemptDoc{{ID: "review-a1", Ordinal: 1, State: "completed"}}
	level := 0
	reviewed := &taskDoc{ID: "builder", Key: "builder", State: "completed", Binding: dagSelection{RouteModel: &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{PoolID: "pool-1"}}},
		Attempts: []*attemptDoc{{ID: "builder-a1", Ordinal: 1, State: "completed", Level: &level, Worktree: &worktreeDoc{Branch: "builder"}}}}
	reviewed.Current, reviewed.State = "builder-a1", "completed"
	verdict := &verdictDoc{Decision: "reject", Reasons: "add boundary coverage", ReviewedTaskID: reviewed.ID, ReviewedAttemptID: "builder-a1"}
	reviewer.Attempts[0].Verdict = verdict
	run.Tasks = append(run.Tasks, reviewed)
	f.s.orderEscalation(&transitions{}, run, reviewer, reviewer.Attempts[0], reviewed, reviewed.Attempts[0])
	if reviewer.ReviewContext == nil || reviewer.ReviewContext.Decision != "reject" || reviewer.ReviewContext.Reasons != "add boundary coverage" {
		t.Fatalf("automatic escalation did not retain prior verdict for reviewer: %+v", reviewer.ReviewContext)
	}
	plan, err := f.s.planTaskAdmission(f.ctx, f.producer(), run, reviewer.ID, true)
	if err != nil {
		t.Fatalf("plan automatic reviewer retry: %v", err)
	}
	if len(plan.InputContext) != 1 || plan.InputContext[0].Kind != "prior_verdict" || plan.InputContext[0].Text != "Prior verdict for this re-review: reject\nReviewer reasons:\nadd boundary coverage" {
		t.Fatalf("automatic re-review input context = %+v", plan.InputContext)
	}
}

func TestReview398RulingLogRedactsText(t *testing.T) {
	s, run, endpoint, _ := heldReviewRun(t)
	const ruling = "keep the parser change; add boundary coverage"
	cmd := seam.DAGTaskCommand{Endpoint: endpoint, CommandID: "log-ruling", RunID: run.RunID, TaskID: run.Tasks[0].ID,
		ExpectedAttemptID: "work-attempt", Action: seam.DAGActionRetryAt, RetryChoice: "member:0", Reason: ruling}
	if _, err := s.ControlDAG(context.Background(), cmd); err != nil {
		t.Fatal(err)
	}
	if err := s.read(run.RunID, func(saved *runDoc) error {
		for _, row := range saved.Logs {
			if row.Event == "operator_retry" {
				if strings.Contains(row.Reason, ruling) || !strings.Contains(row.Reason, "ruling_bytes=") {
					t.Fatalf("operator_retry log exposes ruling or lacks size: %q", row.Reason)
				}
				return nil
			}
		}
		t.Fatal("operator_retry log entry missing")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
