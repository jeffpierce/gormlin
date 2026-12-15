package goals

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestArchivedChildAssignmentBackfillsPausedGoal(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, originalTarget{}, nil)
	coord := seam.ConversationCoordinate{ConversationID: "goal-chat", StandingAgentID: "lead", HeadID: "head"}
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal", DirectHumanRequest: true}
	spec := seam.GoalSpec{Objective: "finish the child work", Target: seam.GoalTarget{StandingAgentID: "lead", Original: coord}}
	created, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, operator)
	if err != nil {
		t.Fatal(err)
	}
	const origin, chat = "legacy-child", "child-chat"
	if err := s.LinkGoalChildOrigin(ctx, created.GoalID, created.Revision, origin); err != nil {
		t.Fatal(err)
	}
	_, err = s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause", Action: seam.GoalPause,
		GoalID: created.GoalID, GoalRevision: created.Revision}, operator)
	if err != nil {
		t.Fatal(err)
	}
	admission := seam.ChildAdmission{WorkOriginID: origin, Child: seam.ConversationCoordinate{ConversationID: chat, StandingAgentID: "helper"}}
	body, err := json.Marshal(map[string]seam.ChildAdmission{"admission": admission})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Jobs.Write(jobfiles.Job{ID: origin, Kind: "child", State: "done", Body: body}); err != nil {
		t.Fatal(err)
	}
	if err := h.Jobs.Archive(origin); err != nil {
		t.Fatal(err)
	}
	restarted := NewStore(h, originalTarget{}, nil)
	if err := restarted.RecoverRetainedGoalChildren(ctx); err != nil {
		t.Fatal(err)
	}
	reopened := NewStore(h, originalTarget{}, nil)
	if goal, state, held, err := reopened.GoalChildConversationHold(ctx, chat); err != nil || goal != created.GoalID || state != seam.GoalPaused || !held {
		t.Fatalf("archived child after backfill: goal=%s state=%s held=%v err=%v", goal, state, held, err)
	}
}
