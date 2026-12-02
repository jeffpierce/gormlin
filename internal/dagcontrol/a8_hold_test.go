package dagcontrol

import (
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// After an A8 refusal Advance returns merge_conflict_inputs_recurred (dag/worktree_conflict_refresh.go
// supersedeForAdmission). The pass holds the run with that cause and arms its backoff; a second refusal
// doubles the backoff; the due pass whose retry admits the task ends the hold.
func TestA8RefusalHoldsRunAndRetriesAtBackoff(t *testing.T) {
	a8 := errors.Join(seam.TypedError{Code: seam.CodeDAGHeld, Message: "A predecessor ref moved during admission and moved back.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "merge_conflict_inputs_recurred"}})
	run := seam.DAGRunSummary{RunID: "run-a8", State: "running"}
	s := &Service{holds: map[seam.OpaqueID]holdState{}}
	before := time.Now()
	out := passUnit(t, s, func(unit *diag.Unit) {
		settlePass(unit, admissionsPerScan, s.recordRun(unit, run, "dependency_admission", a8, time.Now(), true), false)
	})
	requireFields(t, out, "DAG reconciliation held", "stage=dependency_admission", "cause.type=merge_conflict_inputs_recurred", "counts.runs_held=1")
	first, held := s.holds[run.RunID]
	if !held || first.reason != "dependency_admission:ERR-DAG-HELD:merge_conflict_inputs_recurred" || first.delay != time.Second ||
		first.until.Before(before.Add(time.Second)) || first.until.After(time.Now().Add(time.Second)) {
		t.Fatalf("A8 hold = %+v (held=%v), want dependency_admission:ERR-DAG-HELD:merge_conflict_inputs_recurred due in 1s", first, held)
	}
	if due := s.nextDue(); !due.Equal(first.until) {
		t.Fatalf("the A8 hold's retry is not armed: next due %v, hold until %v", due, first.until)
	}
	passUnit(t, s, func(unit *diag.Unit) {
		settlePass(unit, admissionsPerScan, s.recordRun(unit, run, "dependency_admission", a8, time.Now(), true), false)
	})
	if again := s.holds[run.RunID]; again.tries != 2 || again.delay != 2*time.Second {
		t.Fatalf("a second A8 refusal did not back off: %+v", again)
	}
	passUnit(t, s, func(unit *diag.Unit) {
		settlePass(unit, admissionsPerScan, s.recordRun(unit, run, "dependency_admission", nil, time.Now(), true), false)
	})
	if h, still := s.holds[run.RunID]; still {
		t.Fatalf("the due pass that admitted the task left the run held: %+v", h)
	}
}
