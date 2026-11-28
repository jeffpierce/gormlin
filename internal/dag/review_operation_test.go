package dag

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Review transitions carry the invocation operation of the attempt they
// change, as attempt_reconciled and worker_hold do, through the real logger.
func TestReviewTransitionsCarryOperation(t *testing.T) {
	one := 1
	reviewRun := func(pool bool) (*runDoc, *taskDoc, *attemptDoc, *taskDoc, *attemptDoc) {
		xa := &attemptDoc{ID: "work-attempt", State: "completed", Level: &one, OperationID: "op-work"}
		x := &taskDoc{ID: "work", Key: "work", Current: "work-attempt", State: "completed", Attempts: []*attemptDoc{xa}}
		if pool {
			x.Binding.RouteModel = &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{PoolID: "pool"}}
		}
		a := &attemptDoc{ID: "review-attempt", State: "completed", OperationID: "op-review",
			Verdict: &verdictDoc{Decision: "reject", Reasons: "synthetic", ReviewedTaskID: "work", ReviewedAttemptID: "work-attempt"}}
		rt := &taskDoc{ID: "reviewer", Key: "review", Current: "review-attempt", Attempts: []*attemptDoc{a}}
		return &runDoc{RunID: "run", Tasks: []*taskDoc{x, rt}}, rt, a, x, xa
	}
	s := &Store{}
	log, _, read := realDiagLogger(t, slog.LevelInfo)
	rec := &transitions{}
	r, rt, a, x, xa := reviewRun(true)
	s.orderEscalation(rec, r, rt, a, x, xa)
	r, rt, a, x, xa = reviewRun(false) // pinned model: held for the operator
	s.orderEscalation(rec, r, rt, a, x, xa)
	r, rt, a, _, _ = reviewRun(false)
	a.Verdict = nil
	rt.Spec.Reviews = "work"
	s.settleVerdicts(rec, r) // no verdict: reviewer_hold
	writeTransitions(context.Background(), log, "run", rec.rows)
	want := map[string]string{"review_escalation": "op-work", "review_hold": "op-work", "reviewer_hold": "op-review"}
	lines := unitLines(read(), unitTransition)
	if len(lines) != len(want) {
		t.Fatalf("transition lines=%d want %d: %v", len(lines), len(want), lines)
	}
	for _, l := range lines {
		f, _ := l["fields"].(map[string]any)
		name, _ := f["transition"].(string)
		if l["operation_id"] != want[name] {
			t.Errorf("%s: operation_id=%v want %s", name, l["operation_id"], want[name])
		}
		if testing.Verbose() {
			t.Logf("%s: operation_id=%v", name, l["operation_id"])
		}
	}
}
