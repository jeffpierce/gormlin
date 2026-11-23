package goals

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPriorGoalAttributionQualification(t *testing.T) {
	at := time.Now().UTC()
	candidate := seam.GoalChildAttributionCandidate{WorkOriginID: "child", GoalRevision: 3}
	verified := seam.GoalUsageAttributionRepair{Candidate: candidate, Source: seam.GoalChildWorkSource{OperationID: "original"}, ObservedAt: at.Add(time.Second)}
	// An attributed attempt is its membership, which names the child origin and source operation recovery chose.
	member := membershipRecord{AttemptID: "wrong", GoalRevision: 3, WorkRole: "delegated", LinkedAt: at, OriginID: "child", SourceOperationID: "later"}
	g := &goal{body: goalBody{goalHistory: goalHistory{Memberships: []membershipRecord{member}}}}
	if !qualifyPriorAttribution(g, verified) || len(g.body.Unallocated) != 1 || len(g.body.Memberships) != 1 {
		t.Fatal("proven incorrect repair was not qualified without deleting history")
	}
	if qualifyPriorAttribution(g, verified) {
		t.Fatal("replayed qualification changed state")
	}
	g = &goal{body: goalBody{goalHistory: goalHistory{Memberships: []membershipRecord{member}}}}
	if !qualifyUnprovenAttribution(g, seam.GoalUsageAttributionRepair{Candidate: candidate, ObservedAt: at.Add(time.Second)}) || len(g.body.Unallocated) != 1 || len(g.body.Memberships) != 1 {
		t.Fatal("unproven source was not left incomplete")
	}
	oldSnapshot := seam.GoalAccountingSnapshot{Accounting: seam.GoalAccountingView{UnallocatedAttemptIDs: []seam.OpaqueID{}}}
	if !snapshotMissesUnallocated(g, oldSnapshot) {
		t.Fatal("old complete snapshot was not qualified as stale")
	}
	oldSnapshot.Accounting.UnallocatedAttemptIDs = []seam.OpaqueID{"wrong"}
	if snapshotMissesUnallocated(g, oldSnapshot) {
		t.Fatal("refreshed partial snapshot was incorrectly marked stale")
	}
}
