package goalruntime

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestResumeAfterGoalEditStartsContinuationAtCurrentRevision(t *testing.T) {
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
	// Nothing else starts this goal: no turn is running and the latest decision is not a parked one, so no
	// check-in will ever wake it. The Resume must therefore start the continuation itself, at the edited revision.
	if kickoffErr != nil {
		t.Fatalf("Resume after a goal edit kickoff=%v, want a continuation started", kickoffErr)
	}
	pending, err := conversations.ReadPendingWakes(ctx, chat.Conversation.StandingAgentID, chat.Conversation.ConversationID, 0, 10)
	if err != nil || len(pending.Wakes) != 1 {
		t.Fatalf("Resume after a goal edit left %d pending wakes (want 1): %+v %v", len(pending.Wakes), pending.Wakes, err)
	}
	page, err := store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p", Limit: 1, Projection: seam.GoalReadCurrent})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("read goal: %+v %v", page, err)
	}
	d, err := store.ResumeBoundaryDecision(ctx, created.GoalID, "resume")
	if err != nil || d == nil || d.GoalRevision != page.Goals[0].Revision || d.Outcome != seam.GoalBoundaryContinueReady {
		t.Fatalf("continuation decision=%+v err=%v, want continue_ready at current revision %d", d, err, page.Goals[0].Revision)
	}
	if !strings.Contains(logs.String(), `msg="goal resume recovery at current revision"`) || !strings.Contains(logs.String(), "cause=goal_changed_after_resume") {
		t.Fatalf("log omitted the cause:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("a Resume that started a continuation logged ERROR:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), `msg="goal resume recovery skipped"`) {
		t.Fatalf("stale skip log still emitted")
	}
}
