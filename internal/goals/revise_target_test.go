package goals

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlin_bugs:481: the agent that created a goal revised its constraints from
// a later turn of the same conversation (head moved from generation 513 to
// 542) and was refused 'revision cannot change the original target'. A revise
// now keeps the saved target whatever the command carried.
func TestReviseFromLaterTurnKeepsTarget(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil, nil)
	original := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h513", Generation: 513}
	agent := seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "p1", SourceOperationID: "op1", SourceConversationID: "c1", SourceHumanMessageID: "m1", DirectHumanRequest: true, StandingAgentID: "a1"}
	spec := seam.GoalSpec{Objective: "ship", Constraints: []string{"old rule; invented clause"},
		Steps: []seam.GoalStep{{Text: "one", Status: "pending"}}, Target: seam.GoalTarget{StandingAgentID: "a1", Original: original}}
	created, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "c", Action: seam.GoalCreate, Spec: &spec}, agent)
	if err != nil {
		t.Fatal(err)
	}
	later := spec
	later.Constraints = []string{"old rule"}
	later.Target = seam.GoalTarget{StandingAgentID: "a1", Original: seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h542", Generation: 542}}
	if _, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "r", Action: seam.GoalRevise, GoalID: created.GoalID, Spec: &later}, agent); err != nil {
		t.Fatalf("revise from a later turn: %v", err)
	}
	page, err := store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", StandingAgentID: "a1", Limit: 1, Projection: seam.GoalReadCurrent})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("read: %v %v", err, page.Goals)
	}
	got := page.Goals[0].Spec
	if len(got.Constraints) != 1 || got.Constraints[0] != "old rule" {
		t.Fatalf("constraints = %v", got.Constraints)
	}
	if got.Target.Original != original {
		t.Fatalf("target moved: %+v", got.Target.Original)
	}
}
