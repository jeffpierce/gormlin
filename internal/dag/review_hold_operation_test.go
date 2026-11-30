package dag

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The fallback hold saved after a refusal carries the reviewed attempt's
// operation ID on its own dag.review.hold event. Real run write and logger.
func TestFallbackHoldCarriesOperation(t *testing.T) {
	s, run, reviewed, _ := taskStore("", "a", "b")
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.homes = h
	log, _, read := realDiagLogger(t, slog.LevelInfo)
	s.log = log
	level := 0
	reviewed.Key, reviewed.Spec.Key, reviewed.State, reviewed.Current = "work", "work", "pending", "work-attempt"
	reviewed.Attempts = []*attemptDoc{{ID: reviewed.Current, State: "completed", Level: &level, OperationID: "op-work", CreatedAt: now()}}
	reviewed.Pending = &pendingEscalation{ReviewerTaskID: "reviewer", ReviewerAttemptID: "review-attempt", MinLevel: 1}
	reviewer := &taskDoc{ID: "reviewer", Key: "review", Spec: seam.DAGTaskSpec{Key: "review", Reviews: "work"}, State: "pending", Current: "review-attempt", Attempts: []*attemptDoc{{ID: "review-attempt", State: "completed", OperationID: "op-review", Verdict: &verdictDoc{Decision: seam.DAGVerdictReject, Reasons: "needs evidence", ReviewedTaskID: reviewed.ID, ReviewedAttemptID: reviewed.Current}}}}
	run.CreatedAt, run.State, run.Tasks = now(), "running", []*taskDoc{reviewed, reviewer}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	held, err := s.holdAfterRefusalContext(context.Background(), run.RunID, reviewed.ID)
	if err != nil || !held {
		t.Fatalf("held=%v err=%v", held, err)
	}
	again, err := s.holdAfterRefusalContext(context.Background(), run.RunID, reviewed.ID)
	if err != nil || again {
		t.Fatalf("second hold: held=%v err=%v", again, err)
	}
	lines := unitLines(read(), unitReviewHoldSave)
	if len(lines) != 2 {
		t.Fatalf("lines=%d", len(lines))
	}
	if l := lines[0]; l["operation_id"] != "op-work" || l["outcome"] != "held" || l["effect_state"] != "committed" || l["cause"] == nil {
		t.Errorf("hold: %v", l)
	}
	if l := lines[1]; l["outcome"] != "noop" || l["effect_state"] != "none" {
		t.Errorf("repeat: %v", l)
	}
	if testing.Verbose() {
		for _, l := range lines {
			t.Logf("hold: level=%v outcome=%v effect=%v operation_id=%v", l["level"], l["outcome"], l["effect_state"], l["operation_id"])
		}
	}
}
