package goalruntime

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestResumeAfterOperatorStopPauseQueuesFreshTurn(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	c := conversation.NewStore(h, nil)
	if err := c.EnableTranscriptFiles(filepath.Join(t.TempDir(), "transcripts")); err != nil {
		t.Fatal(err)
	}
	chat, err := c.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "chat"}, Title: "Goal"})
	if err != nil {
		t.Fatal(err)
	}
	g := goals.NewStore(h, NewTargetResolver(c), nil)
	r := New(g, nil)
	spec := seam.GoalSpec{Objective: "continue after stop", Target: seam.GoalTarget{StandingAgentID: chat.Conversation.StandingAgentID, Original: chat.Conversation}}
	created, err := g.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create-resume-stop", Action: seam.GoalCreate, Spec: &spec},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	d, err := g.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "stopped-turn", OperatorStop: true})
	if err != nil || d.Outcome != seam.GoalBoundaryAwaitOperator {
		t.Fatalf("stop boundary: %+v %v", d, err)
	}
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true, SourceConversationID: chat.Conversation.ConversationID}
	r.SetCommandKickoff(func(ctx context.Context, receipt seam.GoalReceipt, caller seam.GoalCommandContext) error {
		if receipt.Action != seam.GoalResume {
			return nil
		}
		return r.ResumeKickoff(ctx, ctx, c, receipt, caller, syntheticChildRoute)
	})
	paused, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause-stop", Action: seam.GoalPause, GoalID: created.GoalID, GoalRevision: created.Revision}, caller)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume-stop", Action: seam.GoalResume, GoalID: created.GoalID, GoalRevision: paused.Revision}, caller); err != nil {
		t.Fatalf("Resume kickoff after operator stop: %v", err)
	}
	pending, err := c.ReadPendingWakes(ctx, chat.Conversation.StandingAgentID, chat.Conversation.ConversationID, 0, 10)
	if err != nil || len(pending.Wakes) != 1 {
		t.Fatalf("Resume did not queue a fresh turn: wakes=%+v err=%v", pending.Wakes, err)
	}
}
