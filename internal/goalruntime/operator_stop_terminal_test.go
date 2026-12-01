package goalruntime

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type operatorStopTerminalStore struct{}

func (operatorStopTerminalStore) OpenMessageWorkProducer(context.Context, context.Context, seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, seam.Accepted, error) {
	return nil, seam.WorkProducerIdentity{}, seam.Accepted{}, nil
}
func (operatorStopTerminalStore) AdmitWake(context.Context, *conversation.WorkProducer, seam.WakeCreateCommand, ...conversation.WakeAdmissionCommitHook) (seam.WakeAdmission, error) {
	return seam.WakeAdmission{}, nil
}
func (operatorStopTerminalStore) ListPendingInboxForConversation(context.Context, seam.OpaqueID, seam.OpaqueID) ([]seam.InboxItem, error) {
	return nil, nil
}

func TestObserveTerminalClassifiesOperatorCancelledTurnWithoutBlockingGoal(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := New(goals.NewStore(h, originalTarget{}, nil), nil)
	coord := seam.ConversationCoordinate{ConversationID: "chat", StandingAgentID: "agent", HeadID: "head"}
	spec := seam.GoalSpec{Objective: "keep going", Target: seam.GoalTarget{StandingAgentID: "agent", Original: coord}}
	created, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create-terminal-stop", Action: seam.GoalCreate, Spec: &spec},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := seam.GoalExecutionSnapshot{GoalID: created.GoalID, PrincipalID: "principal", StandingAgentID: "agent", OperationID: "cancelled-operation", WorkRole: "primary"}
	terminalErr := r.ObserveTerminal(ctx, ctx, operatorStopTerminalStore{}, snapshot,
		seam.SendCommand{ConversationID: coord.ConversationID}, seam.BindingCoordinate{}, seam.WorkBindingIntent{}, nil, 0, seam.OutcomeCancelled, nil, false)
	page, err := r.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "principal", Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("read goal: goals=%+v err=%v", page.Goals, err)
	}
	view := page.Goals[0]
	if view.State != seam.GoalActive || view.Blocker != nil {
		t.Fatalf("operator-cancelled turn blocked goal: state=%s blocker=%+v", view.State, view.Blocker)
	}
	if len(view.Continuations) == 0 || view.Continuations[len(view.Continuations)-1].Outcome != seam.GoalBoundaryAwaitOperator {
		t.Fatalf("terminal path did not classify operator cancellation: continuations=%+v", view.Continuations)
	}
	if terminalErr != nil {
		t.Fatalf("terminal observation: %v", terminalErr)
	}
}
