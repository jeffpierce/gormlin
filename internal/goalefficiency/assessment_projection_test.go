package goalefficiency

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAssessmentUsesNewestFullSnapshotWithoutSummingHistory(t *testing.T) {
	oldCount, latestCount := int64(40), int64(60)
	acceptance := seam.GoalEfficiencyAcceptanceEvent{GoalID: "goal-1", GoalRevision: 4, CompletionReceiptID: "receipt-1"}
	old := seam.GoalAccountingSnapshot{SnapshotID: "snap-1", GoalID: acceptance.GoalID, GoalRevision: 4,
		CompletionReceiptID: acceptance.CompletionReceiptID, State: "settled",
		Accounting: seam.GoalAccountingView{Coverage: "complete", Counters: seam.UsageCounters{TotalTokens: &oldCount}}}
	latest := seam.GoalAccountingSnapshot{SnapshotID: "snap-2", GoalID: acceptance.GoalID, GoalRevision: 4,
		CompletionReceiptID: acceptance.CompletionReceiptID, PreviousSnapshotID: old.SnapshotID, State: "settled",
		Accounting: seam.GoalAccountingView{Coverage: "complete", Counters: seam.UsageCounters{TotalTokens: &latestCount}}}
	chain, state, _ := terminalSnapshots([]seam.GoalAccountingSnapshot{old, latest}, acceptance)
	if state != "complete" || len(chain) != 2 || chain[0].SnapshotID != latest.SnapshotID {
		t.Fatalf("terminal chain = (%v, %q), want newest-first complete chain", chain, state)
	}
	attempts := []seam.GoalAttemptAccounting{{Membership: seam.GoalUsageMembership{AttemptID: "attempt-1"}, Coverage: "complete", Counters: seam.UsageCounters{TotalTokens: &latestCount}}}
	result := tokenAttemptResult(&seam.GoalEfficiencyTokenBaseline{Metric: "total_tokens", Value: "30"}, attempts, chain, state, "", true)
	if result.State != "eligible" || result.Observed == nil || *result.Observed != "60" || result.Ratio == nil || *result.Ratio != "2" {
		t.Fatalf("result = %#v, want latest full snapshot 60 / 30 = 2", result)
	}
}

func TestAssessmentLeavesUnknownCounterUnknown(t *testing.T) {
	snapshot := seam.GoalAccountingSnapshot{SnapshotID: "snap", GoalID: "goal-1", CompletionReceiptID: "receipt-1", State: "settled",
		Accounting: seam.GoalAccountingView{Coverage: "complete"}}
	acceptance := seam.GoalEfficiencyAcceptanceEvent{GoalID: snapshot.GoalID, CompletionReceiptID: snapshot.CompletionReceiptID}
	chain, state, _ := terminalSnapshots([]seam.GoalAccountingSnapshot{snapshot}, acceptance)
	attempts := []seam.GoalAttemptAccounting{{Membership: seam.GoalUsageMembership{AttemptID: "attempt-unknown"}, Coverage: "complete"}}
	result := tokenAttemptResult(&seam.GoalEfficiencyTokenBaseline{Metric: "total_tokens", Value: "1"}, attempts, chain, state, "", true)
	if result.State != "unavailable" || result.Observed != nil || result.Ratio != nil {
		t.Fatalf("unavailable counter was converted: %#v", result)
	}
}

func TestAssessmentRejectsDisconnectedSnapshotCycle(t *testing.T) {
	accepted := seam.GoalEfficiencyAcceptanceEvent{GoalID: "goal", GoalRevision: 2, CompletionReceiptID: "receipt"}
	count := int64(8)
	root := seam.GoalAccountingSnapshot{SnapshotID: "root", GoalID: accepted.GoalID, GoalRevision: 2, CompletionReceiptID: accepted.CompletionReceiptID, State: "settled",
		Accounting: seam.GoalAccountingView{Coverage: "complete", Counters: seam.UsageCounters{TotalTokens: &count}}}
	cycleA := seam.GoalAccountingSnapshot{SnapshotID: "cycle-a", GoalID: accepted.GoalID, GoalRevision: 2, CompletionReceiptID: accepted.CompletionReceiptID, PreviousSnapshotID: "cycle-b", State: "settled"}
	cycleB := seam.GoalAccountingSnapshot{SnapshotID: "cycle-b", GoalID: accepted.GoalID, GoalRevision: 2, CompletionReceiptID: accepted.CompletionReceiptID, PreviousSnapshotID: "cycle-a", State: "settled"}
	_, state, _ := terminalSnapshots([]seam.GoalAccountingSnapshot{root, cycleA, cycleB}, accepted)
	if state != "unavailable" {
		t.Fatalf("snapshot lineage state = %q, want unavailable for disconnected cycle", state)
	}
}
