package goalruntime

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalConversationStopLogFollowsCallback(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := New(goals.NewStore(h, originalTarget{}, nil), nil)
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	spec := seam.GoalSpec{Objective: "observe stop", Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	created, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)
	refs := []seam.GoalChildOriginReference{{WorkOriginID: "child1", State: "outstanding"}}
	r.SetChildStopper(func(context.Context, seam.OpaqueID, []seam.GoalChildOriginReference) error {
		if strings.Contains(logs.String(), "stop observations recorded") || strings.Contains(logs.String(), "cancel requested") {
			t.Error("reported completion or cancellation before the callback returned")
		}
		return errors.New("synthetic cancellation uncertainty")
	})
	if err := r.endOutstandingWork(ctx, created.GoalID, "p1", refs, CauseGoalStopped); err == nil {
		t.Fatal("missing callback error")
	}
	if text := logs.String(); !strings.Contains(text, "stop handling started") || !strings.Contains(text, "stop handling incomplete") || strings.Contains(text, "stop observations recorded") || strings.Contains(text, "keep running") {
		t.Fatalf("failure log: %s", text)
	}
	logs.Reset()
	r.SetChildStopper(func(context.Context, seam.OpaqueID, []seam.GoalChildOriginReference) error {
		if strings.Contains(logs.String(), "stop observations recorded") {
			t.Error("reported completion before callback returned")
		}
		return nil
	})
	if err := r.endOutstandingWork(ctx, created.GoalID, "p1", refs, CauseGoalStopped); err != nil {
		t.Fatal(err)
	}
	if text := logs.String(); !strings.Contains(text, "stop observations recorded") || strings.Contains(text, "stop handling finished") || strings.Contains(text, "cancel requested") {
		t.Fatalf("success log: %s", text)
	}
}
