package goalruntime

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestResumeRouteTreatsLaterGoalEditAsNoop(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homestest.Open(t, t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	conversations := conversation.NewStore(h, logger)
	if err := conversations.EnableTranscriptFiles(filepath.Join(t.TempDir(), "transcripts")); err != nil {
		t.Fatal(err)
	}
	chat, err := conversations.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "resume-revision-chat"}})
	if err != nil {
		t.Fatal(err)
	}
	store := goals.NewStore(h, NewTargetResolver(conversations), logger)
	runtime := New(store, nil)
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true, SourceConversationID: chat.Conversation.ConversationID}
	spec := seam.GoalSpec{Objective: "finish", Steps: []seam.GoalStep{{Text: "work", Status: seam.GoalStepPending}},
		Target: seam.GoalTarget{StandingAgentID: chat.Conversation.StandingAgentID, Original: chat.Conversation}}
	created, err := runtime.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, caller)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "prior-turn"}); err != nil {
		t.Fatal(err)
	}
	paused, err := runtime.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause", Action: seam.GoalPause,
		GoalID: created.GoalID, GoalRevision: created.Revision}, caller)
	if err != nil {
		t.Fatal(err)
	}
	var kickoffErr error
	runtime.SetCommandKickoff(func(ctx context.Context, receipt seam.GoalReceipt, caller seam.GoalCommandContext) error {
		if receipt.Action != seam.GoalResume {
			return nil
		}
		edited := spec
		edited.Objective = "finish after todo edit"
		if _, err := runtime.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "edit-after-resume",
			Action: seam.GoalRevise, GoalID: receipt.GoalID, GoalRevision: receipt.Revision, Spec: &edited}, caller); err != nil {
			return err
		}
		kickoffErr = runtime.ResumeKickoff(ctx, ctx, conversations, receipt, caller, syntheticChildRoute)
		return kickoffErr
	})
	resumed, err := runtime.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume", Action: seam.GoalResume,
		GoalID: created.GoalID, GoalRevision: paused.Revision}, caller)
	if err != nil || resumed.Action != seam.GoalResume {
		t.Fatalf("Resume route result=%+v err=%v", resumed, err)
	}
	var notStarted ResumeNotStarted
	if !errors.As(kickoffErr, &notStarted) || notStarted.Cause != "The goal changed after Resume; no continuation was started." {
		t.Fatalf("changed goal kickoff=%v, want a harmless no-op", kickoffErr)
	}
	pending, err := conversations.ReadPendingWakes(ctx, chat.Conversation.StandingAgentID, chat.Conversation.ConversationID, 0, 10)
	if err != nil || len(pending.Wakes) != 0 {
		t.Fatalf("revision-only goal edit started a wake: %+v %v", pending.Wakes, err)
	}
	if !strings.Contains(logs.String(), `msg="goal resume recovery skipped"`) || !strings.Contains(logs.String(), "cause=goal_changed_after_resume") {
		t.Fatalf("no-op log omitted the cause:\n%s", logs.String())
	}
}
