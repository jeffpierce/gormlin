package goals

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The move a person makes from the Goals panel: the goal's target becomes the
// chosen chat, an occupied chat or a finished goal is refused with the reason,
// and an agent needs the person's request in the turn.
func TestMoveAttachesTheGoalToTheChosenChat(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	s := NewStore(h, successorTestResolver{}, slog.New(slog.NewTextHandler(&logs, nil)))
	op := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal"}
	create := func(id seam.OpaqueID, chat seam.OpaqueID) seam.GoalReceipt {
		r, e := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: id, Action: seam.GoalCreate,
			Spec: &seam.GoalSpec{Objective: "objective " + string(chat), Target: seam.GoalTarget{StandingAgentID: "agent",
				Original: seam.ConversationCoordinate{ConversationID: chat, StandingAgentID: "agent", HeadID: "head"}}}}, op)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	move := func(goal seam.OpaqueID, to seam.OpaqueID, caller seam.GoalCommandContext) (seam.GoalReceipt, error) {
		return s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(),
			Action: seam.GoalMove, GoalID: goal, MoveTo: to}, caller)
	}
	first := create("first", "x")
	second := create("second", "y")

	moved, err := move(first.GoalID, "z", op)
	if err != nil {
		t.Fatal(err)
	}
	if moved.State != seam.GoalActive || !strings.Contains(moved.Reason, "from conversation x to z") {
		t.Fatalf("move receipt: %+v", moved)
	}
	page, err := s.ReadGoal(ctx, seam.GoalReadQuery{GoalID: first.GoalID, PrincipalID: "principal", Limit: 1})
	if err != nil || len(page.Goals) != 1 || page.Goals[0].Target.Current.ConversationID != "z" {
		t.Fatalf("goal did not move: %+v %v", page, err)
	}

	var typed seam.TypedError
	if _, err = move(first.GoalID, "y", op); !errors.As(err, &typed) || typed.Code != seam.CodeGoalActiveExists || !strings.Contains(err.Error(), string(second.GoalID)) {
		t.Fatalf("occupied chat: %v", err)
	}
	var moveLines []string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, `msg="goal moved"`) {
			moveLines = append(moveLines, line)
		}
	}
	if len(moveLines) != 1 {
		t.Fatalf("expected one saved move receipt after the accepted and refused moves, got %v", moveLines)
	}
	for _, field := range []string{"receipt=true", "receipt_id=" + string(moved.ReceiptID), "goal_id=" + string(first.GoalID),
		"actor=operator", "from_conversation_id=x", "to_conversation_id=z"} {
		if !strings.Contains(moveLines[0], field) {
			t.Errorf("move receipt missing %s: %s", field, moveLines[0])
		}
	}
	agent := seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "principal", StandingAgentID: "agent"}
	if _, err = move(first.GoalID, "w", agent); err == nil || !strings.Contains(err.Error(), "operator's request") {
		t.Fatalf("agent move without a request: %v", err)
	}
	agent.DirectHumanRequest, agent.SourceHumanMessageID = true, "human"
	if _, err = move(first.GoalID, "w", agent); err != nil {
		t.Fatalf("agent move on request: %v", err)
	}
	if _, err = s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "stop", Action: seam.GoalStop, GoalID: second.GoalID}, op); err != nil {
		t.Fatal(err)
	}
	if _, err = move(second.GoalID, "v", op); err == nil || !strings.Contains(err.Error(), "finished") {
		t.Fatalf("stopped goal moved: %v", err)
	}
}
