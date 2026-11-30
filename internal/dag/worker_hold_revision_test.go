package dag

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
)

// The worker_hold event cites the run revision that holds the hold, not the
// one before the save. Real run write and logger.
func TestWorkerHoldCitesSavedRevision(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	log, _, read := realDiagLogger(t, slog.LevelInfo)
	s := &Store{homes: h, log: log}
	task := &taskDoc{ID: "task", Key: "task", Current: "attempt", State: "running", Attempts: []*attemptDoc{{ID: "attempt", State: "running", OperationID: "op"}}}
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now(), Tasks: []*taskDoc{task},
		Holds: []*holdDoc{{ID: "hold", TaskID: "task", AttemptID: "attempt", State: holdOpen}}}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	before := s.reg.runs["run"].Revision
	saved, err := s.commitReconciledSaved(context.Background(), "run", []observed{{task: "task", attempt: "attempt", operation: "op", invoked: true}})
	if err != nil || !saved {
		t.Fatalf("saved=%v err=%v", saved, err)
	}
	after := s.reg.runs["run"].Revision
	lines := unitLines(read(), unitTransition)
	if len(lines) != 1 {
		t.Fatalf("transition lines=%d", len(lines))
	}
	f, _ := lines[0]["fields"].(map[string]any)
	if f["transition"] != "worker_hold" || f["run_revision"] != float64(after) || after == before {
		t.Fatalf("worker_hold run_revision=%v before=%d after=%d: %v", f["run_revision"], before, after, lines[0])
	}
	if testing.Verbose() {
		t.Logf("worker_hold run_revision=%v (saved %d, before %d)", f["run_revision"], after, before)
	}
}
