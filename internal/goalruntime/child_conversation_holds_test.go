package goalruntime

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The conversation a goal's child runs in is saved on the goal, so after a
// restart a turn woken there is still the goal's delegated work, and a pause
// still holds that conversation's automatic work. Each process below is a
// fresh goal store over the same files.
func TestGoalChildConversationSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := New(goals.NewStore(h, originalTarget{}, nil), nil)
	coord := seam.ConversationCoordinate{ConversationID: "goal-conversation", StandingAgentID: "lead", HeadID: "h1"}
	spec := seam.GoalSpec{Objective: "ship the pilot", Target: seam.GoalTarget{StandingAgentID: "lead", Original: coord}}
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	created, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, operator)
	if err != nil {
		t.Fatal(err)
	}
	capture := func(r *Runtime, request seam.GoalExecutionCapture) seam.GoalExecutionCaptureReply {
		t.Helper()
		request.PrincipalID = "p1"
		reply, err := r.CaptureGoalExecution(ctx, request)
		if err != nil {
			t.Fatalf("capture %s: %v", request.OperationID, err)
		}
		return reply
	}
	lead := capture(r, seam.GoalExecutionCapture{OperationID: "lead-op", StandingAgentID: "lead", ConversationID: "goal-conversation", WorkRole: "primary"})
	if _, found, err := r.LinkGoalChildOriginToParentOperation(ctx, "lead-op", "origin-child"); err != nil || !found {
		t.Fatalf("link: %v found=%v", err, found)
	}
	if err := r.ActivateGoalChild(ctx, lead.Snapshot, "origin-child", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	first := capture(r, seam.GoalExecutionCapture{OperationID: "child-op", StandingAgentID: "helper", ConversationID: "child-conversation", WorkRole: "delegated",
		InheritedParentOperationID: "lead-op", InheritedWorkOriginID: "origin-child"})
	if !first.Selected || first.Snapshot.GoalID != created.GoalID {
		t.Fatalf("the child's first turn: %+v", first)
	}

	restarted := New(goals.NewStore(h, originalTarget{}, nil), nil)
	if goalID, state, held, err := restarted.HoldGoalChildConversation(ctx, "child-conversation"); err != nil || held || goalID != created.GoalID || state != seam.GoalActive {
		t.Fatalf("after restart, active goal's child conversation: goal %s state %s held %v err %v", goalID, state, held, err)
	}
	woken := capture(restarted, seam.GoalExecutionCapture{OperationID: "woken-op", StandingAgentID: "helper", ConversationID: "child-conversation", WorkRole: "primary"})
	if !woken.Selected || woken.Snapshot.GoalID != created.GoalID || woken.Snapshot.WorkRole != "delegated" || woken.Snapshot.WorkOriginID != "origin-child" {
		t.Fatalf("after restart, a woken child turn: %+v, want the goal's delegated work for origin-child", woken)
	}
	if err := restarted.AttributeWokenChildUsage(ctx, woken.Snapshot, "wake-attempt"); err != nil {
		t.Fatal(err)
	}
	// Open another goal store without a shutdown flush. The wake membership
	// must already be durable even if the process exits before settlement.
	restarted = New(goals.NewStore(h, originalTarget{}, nil), nil)
	if _, _, held, _ := restarted.HoldGoalChildConversation(ctx, "other-conversation"); held {
		t.Fatal("a conversation no child of the goal ran in is held")
	}

	page, err := restarted.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("read: %v", err)
	}
	if len(page.Goals[0].UsageMemberships) != 1 || page.Goals[0].UsageMemberships[0].AttemptID != "wake-attempt" || page.Goals[0].UsageMemberships[0].WorkRole != "delegated" {
		t.Fatalf("reopened usage memberships: %+v", page.Goals[0].UsageMemberships)
	}
	if _, err := restarted.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause", Action: seam.GoalPause,
		GoalID: created.GoalID, GoalRevision: page.Goals[0].Revision}, operator); err != nil {
		t.Fatal(err)
	}
	if goalID, state, held, err := restarted.HoldGoalChildConversation(ctx, "child-conversation"); err != nil || !held || goalID != created.GoalID || state != seam.GoalPaused {
		t.Fatalf("paused goal's child conversation: goal %s state %s held %v err %v", goalID, state, held, err)
	}
	typed := capture(restarted, seam.GoalExecutionCapture{OperationID: "typed-op", StandingAgentID: "helper", ConversationID: "child-conversation", WorkRole: "primary"})
	if typed.Selected || typed.Reason != "child_goal_not_active" {
		t.Fatalf("the person's turn while paused: %+v, want not counted (child_goal_not_active)", typed)
	}
}
