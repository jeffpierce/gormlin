package dag

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReviewRetryDispositionReflectsOutcome(t *testing.T) {
	ctx := context.Background()
	t.Run("attempt bound refusal", func(t *testing.T) {
		s, run, endpoint, _ := boundRun(t, false)
		cmd := seam.DAGTaskCommand{Endpoint: endpoint, CommandID: "retry-bound", RunID: run.RunID, TaskID: "t1", Action: seam.DAGActionRetryAt, RetryChoice: "member:0"}
		out, err := s.ControlDAG(ctx, cmd)
		if typedCause(err) != causeAttemptBound || out.Disposition != "" {
			t.Fatalf("refused retry must not report success: disposition=%q err=%v", out.Disposition, err)
		}
	})
	t.Run("invalid choice refusal", func(t *testing.T) {
		s, run, endpoint, _ := heldReviewRun(t)
		cmd := seam.DAGTaskCommand{Endpoint: endpoint, CommandID: "retry-invalid", RunID: run.RunID, TaskID: "t1", Action: seam.DAGActionRetryAt, RetryChoice: "invalid"}
		out, err := s.ControlDAG(ctx, cmd)
		if typedCause(err) != "retry_choice" || out.Disposition != "" {
			t.Fatalf("refused retry must not report success: disposition=%q err=%v", out.Disposition, err)
		}
	})
	t.Run("successful retry", func(t *testing.T) {
		s, run, endpoint, _ := heldReviewRun(t)
		cmd := seam.DAGTaskCommand{Endpoint: endpoint, CommandID: "retry-success", RunID: run.RunID, TaskID: "t1", Action: seam.DAGActionRetryAt, RetryChoice: "member:0"}
		out, err := s.ControlDAG(ctx, cmd)
		if err != nil || out.Disposition != "review_retried" {
			t.Fatalf("successful retry: disposition=%q err=%v", out.Disposition, err)
		}
	})
}
