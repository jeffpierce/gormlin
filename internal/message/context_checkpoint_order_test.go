package message

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

var _ ContextAttemptReader = (*usage.Store)(nil)

type attemptsByID map[seam.OpaqueID]seam.UsageAttribution

func (m attemptsByID) ContextAttempt(id seam.OpaqueID) (seam.UsageAttribution, bool) {
	a, ok := m[id]
	return a, ok
}

// A wall-clock step back must not make a count from before a compaction look
// newer than the saved summary (a paid repeat compaction and a stale meter),
// nor a count made after it look older (gormlin_bugs:249, K3 row 6).
func TestObservationPredatesCheckpointBySequenceNotClock(t *testing.T) {
	saved := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	later, earlier := saved.Add(2*time.Second), saved.Add(-2*time.Second)
	attempts := attemptsByID{
		"compaction-turn": {AttemptID: "compaction-turn", OperationID: "op-s", Generation: 5, DispatchOrdinal: 3},
		"next-turn":       {AttemptID: "next-turn", OperationID: "op-n", Generation: 6, DispatchOrdinal: 1},
		"x-before":        {AttemptID: "x-before", OperationID: "op-x", Generation: 7, DispatchOrdinal: 1},
		"x-summary-1":     {AttemptID: "x-summary-1", OperationID: "op-x", Generation: 7, DispatchOrdinal: 2, Purpose: "context_summary"},
		"x-summary-2":     {AttemptID: "x-summary-2", OperationID: "op-x", Generation: 7, DispatchOrdinal: 3, Purpose: "context_summary"},
		"x-after":         {AttemptID: "x-after", OperationID: "op-x", Generation: 7, DispatchOrdinal: 4},
		"other-op-same":   {AttemptID: "other-op-same", OperationID: "op-w", Generation: 7, DispatchOrdinal: 1},
		"legacy":          {AttemptID: "legacy", OperationID: "op-old", Generation: 0, DispatchOrdinal: 0},
	}
	handoff := &seam.ContextCheckpoint{ID: "handoff-c", CoveredGeneration: 6, CreatedByOperationID: "op-s",
		Trigger: handoffCheckpointTrigger, SummaryUsageAttemptIDs: []seam.OpaqueID{}, CreatedAt: saved}
	prepared := &seam.ContextCheckpoint{ID: "prep-c", CoveredGeneration: 7, CreatedByOperationID: "op-x",
		Trigger: "auto-threshold", SummaryUsageAttemptIDs: []seam.OpaqueID{"x-summary-1", "x-summary-2"}, CreatedAt: saved}
	cases := []struct {
		name     string
		attempt  seam.OpaqueID
		observed time.Time
		cp       *seam.ContextCheckpoint
		predates bool
		basis    string
	}{
		{"compaction turn counted on a clock ahead of the handoff", "compaction-turn", later, handoff, true, "conversation_generation"},
		{"first turn after the handoff on a clock behind it", "next-turn", earlier, handoff, false, "handoff_covers_committed_head"},
		{"same turn before its summary, clock ahead", "x-before", later, prepared, true, "dispatch_ordinal"},
		{"same turn after its summary, clock behind", "x-after", earlier, prepared, false, "dispatch_ordinal"},
		{"other turn on the covered head", "other-op-same", later, prepared, true, "covered_head_other_operation"},
		{"line written before ordinals: clock decides", "legacy", earlier, prepared, true, "observed_at_no_sequence"},
	}
	for _, c := range cases {
		observed := c.observed
		m := seam.ContextWindowMeasurement{Status: "observed", MeasurementSource: seam.ContextMeasurementRouteInventory,
			AttemptID: c.attempt, ObservedAt: &observed}
		got := ObservationPredatesCheckpoint(attempts, m, c.cp)
		if got.Predates != c.predates || got.Basis != c.basis {
			t.Errorf("%s: predates=%v basis=%s, want predates=%v basis=%s", c.name, got.Predates, got.Basis, c.predates, c.basis)
		}
	}
}
