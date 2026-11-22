package dag

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A run held because a dependency failed has no hold record; compact status must still say why.
func TestCompactHeldByFailedDependencyHasReason(t *testing.T) {
	long := strings.Repeat("x", 3000)
	snap := seam.DAGSnapshot{Run: &seam.DAGRunSnapshot{DAGRunSummary: seam.DAGRunSummary{RunID: "r", State: seam.DAGStateHeld, Revision: 50}, Tasks: []seam.DAGTaskSnapshot{
		{TaskID: "t1", Spec: seam.DAGTaskSpec{Key: "integrate", Instructions: long}, State: seam.DAGStateFailed, Reason: "ERR-CONTEXT-OVERFLOW",
			Attempts: []seam.DAGAttemptSnapshot{{AttemptID: "a1", Ordinal: 1, State: seam.DAGStateFailed, Reports: []seam.DAGWorkerReport{{Kind: seam.DAGReportCompleted, Text: long}}}}},
		{TaskID: "t2", Spec: seam.DAGTaskSpec{Key: "review", DependsOn: []string{"integrate"}}, State: seam.DAGStatePending},
	}}}
	c := compact(snap)
	if len(c.Blocked) != 1 || c.Blocked[0].BlockedBy[0].Cause != "ERR-CONTEXT-OVERFLOW" || c.Blocked[0].BlockedBy[0].AttemptID != "a1" {
		t.Fatalf("blocked = %+v", c.Blocked)
	}
	if c.Run.Why == "" {
		t.Fatal("held run has no why")
	}
	raw, _ := json.Marshal(c)
	if len(raw) > 3000 || strings.Contains(string(raw), strings.Repeat("x", reportBound+1)) {
		t.Fatalf("compact view not compact: %d bytes", len(raw))
	}
}
