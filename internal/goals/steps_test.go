package goals

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCreateDefaultsOmittedStepStatusAndRejectsInvalidStatus(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil, nil)
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	create := func(id, conversation string, status seam.GoalStepStatus) (seam.GoalReceipt, error) {
		spec := seam.GoalSpec{Objective: "ship", Steps: []seam.GoalStep{{Text: "step", Status: status}},
			Target: seam.GoalTarget{StandingAgentID: "a1", Original: seam.ConversationCoordinate{ConversationID: seam.OpaqueID(conversation), StandingAgentID: "a1", HeadID: "h1"}}}
		return store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(id), Action: seam.GoalCreate, Spec: &spec}, caller)
	}
	created, err := create("default", "c1", "")
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", StandingAgentID: "a1", Limit: 1, Projection: seam.GoalReadCurrent})
	if err != nil || len(page.Goals) != 1 || page.Goals[0].Spec.Steps[0].Status != seam.GoalStepPending {
		t.Fatalf("created goal step = %+v, err %v", page.Goals, err)
	}
	if _, err := create("invalid", "c2", "waiting"); err == nil || !strings.Contains(err.Error(), `step 1 has status "waiting"`) {
		t.Fatalf("invalid explicit status accepted or unclear: %v", err)
	}
}

// Protects the shared contract that goal steps are the one checklist: progress
// sets statuses by position, an agent revises only the list, and a restart
// (a second Store over the same home) sees the same states.
func TestStepsProgressReviseAndPersist(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil, nil)
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	agent := seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "p1", SourceOperationID: "op1", StandingAgentID: "a1"}
	spec := seam.GoalSpec{Objective: "ship", Steps: []seam.GoalStep{{Text: "one", Status: "pending"}, {Text: "two", Status: "pending"}},
		Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	created, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k1", Action: seam.GoalCreate, Spec: &spec}, operator)
	if err != nil {
		t.Fatal(err)
	}
	progress := func(id string, rev uint64, updates ...seam.GoalStepUpdate) error {
		_, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(id), Action: seam.GoalProgressAction,
			GoalID: created.GoalID, GoalRevision: rev, Progress: &seam.GoalProgress{Summary: "did it", StepUpdates: updates}}, agent)
		return err
	}
	if err := progress("k2", 1, seam.GoalStepUpdate{Step: 1, Status: seam.GoalStepDone}, seam.GoalStepUpdate{Step: 2, Status: seam.GoalStepInProgress}); err != nil {
		t.Fatal(err)
	}
	if err := progress("k3", 2, seam.GoalStepUpdate{Step: 3, Status: seam.GoalStepDone}); err == nil || !strings.Contains(err.Error(), "step 3 does not exist") {
		t.Fatalf("want the missing step named, got %v", err)
	}
	// An agent may revise only the steps without a direct human request.
	steps := spec
	steps.Steps = []seam.GoalStep{{Text: "one", Status: "done"}, {Text: "two", Status: "in_progress"}, {Text: "three", Status: "pending"}}
	if _, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k4", Action: seam.GoalRevise, GoalID: created.GoalID, GoalRevision: 2, Spec: &steps}, agent); err != nil {
		t.Fatalf("steps-only revise by the agent: %v", err)
	}
	changed := steps
	changed.Objective = "something else"
	if _, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k5", Action: seam.GoalRevise, GoalID: created.GoalID, GoalRevision: 3, Spec: &changed}, agent); err == nil {
		t.Fatal("an agent must not revise the objective without a direct human request")
	}
	reopened := NewStore(h, nil, nil)
	page, err := reopened.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", StandingAgentID: "a1", Limit: 1, Projection: seam.GoalReadCurrent})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("reopen: %v %v", err, page.Goals)
	}
	got := page.Goals[0].Spec.Steps
	if len(got) != 3 || got[0].Status != seam.GoalStepDone || got[1].Status != seam.GoalStepInProgress || got[2].Text != "three" {
		t.Fatalf("steps after reopen: %+v", got)
	}
}

// An agent may not start a second goal on a conversation that has a live one;
// once that goal is stopped (with a reason kept on the receipt) it may.
func TestAgentCreateRefusedWhileGoalLive(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil, nil)
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	agent := seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "p1", SourceOperationID: "op1", DirectHumanRequest: true, SourceHumanMessageID: "m1", StandingAgentID: "a1"}
	spec := seam.GoalSpec{Objective: "first", Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	first, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k1", Action: seam.GoalCreate, Spec: &spec}, operator)
	if err != nil {
		t.Fatal(err)
	}
	second := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k2", Action: seam.GoalCreate, Spec: &spec}
	if _, err := store.ApplyGoal(ctx, second, agent); err == nil || !strings.Contains(err.Error(), string(first.GoalID)) {
		t.Fatalf("want a refusal naming %s, got %v", first.GoalID, err)
	}
	stopped, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k3", Action: seam.GoalStop, GoalID: first.GoalID,
		GoalRevision: first.Revision, Reason: "superseded by plan t1; new goal g2"}, operator)
	if err != nil || stopped.Reason == "" {
		t.Fatalf("stop receipt %+v err %v", stopped, err)
	}
	if _, err := store.ApplyGoal(ctx, second, agent); err != nil {
		t.Fatalf("create after stop: %v", err)
	}
}
