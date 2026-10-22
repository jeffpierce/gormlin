package goalefficiency

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCommandReplayRequiresSameBusinessPayload(t *testing.T) {
	baseline := &seam.GoalEfficiencyTokenBaseline{Metric: "total_tokens", Value: "100", EvidenceRefs: []seam.OpaqueID{"ref-1"}}
	rubricCommand := seam.GoalEfficiencyRubricCommand{
		RubricID: "rubric-1", Name: "Comparable work", ComparableScope: "scope-a", Complexity: "medium", TokenBaseline: baseline,
	}
	savedRubric := seam.GoalEfficiencyRubricVersion{
		RubricID: "rubric-1", Name: "Comparable work", ComparableScope: "scope-a", Complexity: "medium", TokenBaseline: baseline,
	}
	if !rubricReplayMatches(rubricCommand, savedRubric) {
		t.Fatal("equivalent rubric retry did not match")
	}
	rubricCommand.Complexity = "high"
	if rubricReplayMatches(rubricCommand, savedRubric) {
		t.Fatal("changed rubric payload matched a prior command")
	}

	acceptCommand := seam.GoalEfficiencyAcceptanceCommand{
		Action: seam.GoalEfficiencyAccept, GoalID: "goal-2", GoalRevision: 4, CompletionReceiptID: "receipt-2",
		ComparableScope: "scope-a", Complexity: "medium", Summary: "Accepted", EvidenceRefs: []seam.OpaqueID{"evidence-1"},
		SupersedesAcceptanceID: "prior-1",
	}
	savedAcceptance := seam.GoalEfficiencyAcceptanceEvent{
		Action: acceptCommand.Action, GoalID: acceptCommand.GoalID, GoalRevision: acceptCommand.GoalRevision,
		CompletionReceiptID: acceptCommand.CompletionReceiptID, ComparableScope: acceptCommand.ComparableScope,
		Complexity: acceptCommand.Complexity, Summary: acceptCommand.Summary, EvidenceRefs: acceptCommand.EvidenceRefs,
		SupersedesAcceptanceID: acceptCommand.SupersedesAcceptanceID,
	}
	if !acceptanceReplayMatches(acceptCommand, savedAcceptance) {
		t.Fatal("equivalent acceptance retry did not match")
	}
	acceptCommand.SupersedesAcceptanceID = "prior-2"
	if acceptanceReplayMatches(acceptCommand, savedAcceptance) {
		t.Fatal("changed acceptance lineage matched a prior command")
	}
}
