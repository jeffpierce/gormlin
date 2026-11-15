package goals

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPriorGoalAttributionQualification(t *testing.T) {
	at := time.Now().UTC()
	candidate := seam.GoalChildAttributionCandidate{WorkOriginID: "child", GoalRevision: 3}
	old := seam.GoalUsageAttributionRepair{Candidate: candidate, Source: seam.GoalChildWorkSource{OperationID: "later"}, AttemptID: "wrong", Disposition: "attributed", ObservedAt: at}
	verified := seam.GoalUsageAttributionRepair{Candidate: candidate, Source: seam.GoalChildWorkSource{OperationID: "original"}, ObservedAt: at.Add(time.Second)}
	member := membershipRecord{AttemptID: "wrong", GoalRevision: 3, WorkRole: "delegated", LinkedAt: at}
	g := &goal{body: goalBody{Repairs: []seam.GoalUsageAttributionRepair{old}, Memberships: []membershipRecord{member}}}
	if !qualifyPriorAttribution(g, verified) || len(g.body.Unallocated) != 1 || len(g.body.Memberships) != 1 {
		t.Fatal("proven incorrect repair was not qualified without deleting history")
	}
	if qualifyPriorAttribution(g, verified) {
		t.Fatal("replayed qualification changed state")
	}
	shared := old
	shared.Candidate.WorkOriginID = "other-child"
	g = &goal{body: goalBody{Repairs: []seam.GoalUsageAttributionRepair{old, shared}, Memberships: []membershipRecord{member}}}
	if !qualifyPriorAttribution(g, verified) || len(g.body.Memberships) != 1 || len(g.body.Unallocated) != 1 {
		t.Fatal("shared attribution was not retained as unallocated")
	}
	g = &goal{body: goalBody{Repairs: []seam.GoalUsageAttributionRepair{old}, Memberships: []membershipRecord{member}}}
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
