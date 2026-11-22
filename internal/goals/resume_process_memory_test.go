package goals

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A continuation the decision names but this process does not hold died with the
// previous process; Resume must see that instead of waiting on it.
func TestContinuationHeldInProcessOnlyForThisProcess(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, originalTarget{}, nil)
	d := seam.GoalContinuationDecision{Admission: &seam.GoalContinuationAdmission{OperationID: "op", InboxItemID: "item"},
		InboxBinding: &seam.GoalContinuationInboxBinding{InboxItemID: "item"}, ExistingInboxItems: []seam.OpaqueID{"joined"}}
	if op, item := s.ContinuationHeldInProcess(d); op || item {
		t.Fatalf("a fresh process holds nothing: op=%v item=%v", op, item)
	}
	s.mu.Lock()
	s.ops.snapshots["op"] = seam.GoalExecutionSnapshot{OperationID: "op"}
	s.ops.bindings["joined"] = inboxBinding{InboxItemID: "joined"}
	s.mu.Unlock()
	if op, item := s.ContinuationHeldInProcess(d); !op || !item {
		t.Fatalf("this process holds the operation and a joined item: op=%v item=%v", op, item)
	}
}

func TestResumeBoundaryDecisionFindsOnlyTheExactCommand(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, originalTarget{}, nil)
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}
	spec := seam.GoalSpec{Objective: "finish", Target: seam.GoalTarget{StandingAgentID: "a", Original: seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}}}
	created, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, caller)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := s.ResumeBoundaryDecision(ctx, created.GoalID, "resume"); err != nil || d != nil {
		t.Fatalf("no decision before the boundary: %+v %v", d, err)
	}
	want, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryCommandID: "resume"})
	if err != nil {
		t.Fatal(err)
	}
	if d, err := s.ResumeBoundaryDecision(ctx, created.GoalID, "resume"); err != nil || d == nil || d.DecisionID != want.DecisionID {
		t.Fatalf("the exact command's decision: %+v %v", d, err)
	}
	if d, err := s.ResumeBoundaryDecision(ctx, created.GoalID, "other"); err != nil || d != nil {
		t.Fatalf("another command has none: %+v %v", d, err)
	}
}
