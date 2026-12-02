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

// boundaryRaceStore lets the goal's own turn reach its boundary at the seam just before the Resume's
// boundary decision (the pending-inbox read observeCommandBoundary makes right before it decides).
type boundaryRaceStore struct {
	*conversation.Store
	before func()
}

func (s *boundaryRaceStore) ListPendingInboxForConversation(ctx context.Context, conversation, principal seam.OpaqueID) ([]seam.InboxItem, error) {
	if s.before != nil {
		before := s.before
		s.before = nil
		before()
	}
	return s.Store.ListPendingInboxForConversation(ctx, conversation, principal)
}

type resumeFixture struct {
	rt            *Runtime
	store         *goals.Store
	conversations *conversation.Store
	chat          seam.ConversationCoordinate
	caller        seam.GoalCommandContext
	created       seam.GoalReceipt
	logs          *bytes.Buffer
}

func newResumeFixture(t *testing.T) resumeFixture {
	t.Helper()
	ctx := context.Background()
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })
	h, err := homestest.Open(t, t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	conversations := conversation.NewStore(h, logger)
	if err := conversations.EnableTranscriptFiles(filepath.Join(t.TempDir(), "transcripts")); err != nil {
		t.Fatal(err)
	}
	chat, err := conversations.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "resume-join-chat"}})
	if err != nil {
		t.Fatal(err)
	}
	store := goals.NewStore(h, NewTargetResolver(conversations), logger)
	rt := New(store, nil)
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true, SourceConversationID: chat.Conversation.ConversationID}
	spec := seam.GoalSpec{Objective: "finish", Steps: []seam.GoalStep{{Text: "work", Status: seam.GoalStepPending}},
		Target: seam.GoalTarget{StandingAgentID: chat.Conversation.StandingAgentID, Original: chat.Conversation}}
	created, err := rt.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, caller)
	if err != nil {
		t.Fatal(err)
	}
	return resumeFixture{rt: rt, store: store, conversations: conversations, chat: chat.Conversation, caller: caller, created: created, logs: logs}
}

func (f resumeFixture) pauseAndResume(t *testing.T, kickoff func(context.Context, seam.GoalReceipt) error) (kickoffEffect, error) {
	t.Helper()
	ctx := context.Background()
	paused, err := f.rt.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause", Action: seam.GoalPause,
		GoalID: f.created.GoalID, GoalRevision: f.created.Revision}, f.caller)
	if err != nil {
		t.Fatal(err)
	}
	f.rt.SetCommandKickoff(func(ctx context.Context, receipt seam.GoalReceipt, _ seam.GoalCommandContext) error {
		if receipt.Action != seam.GoalResume {
			return nil
		}
		return kickoff(ctx, receipt)
	})
	_, effect, err := f.rt.applyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume", Action: seam.GoalResume,
		GoalID: f.created.GoalID, GoalRevision: paused.Revision}, f.caller)
	return effect, err
}

// The goal's own turn decides between the Resume's reconcile and the Resume's boundary decision. Before the
// fix the operator got ERROR "goal resume refused ... no continuation is running" and a failed Resume, though
// the turn's decision owns the next step.
func TestResumeJoinsTurnBoundaryThatDecidedFirst(t *testing.T) {
	f := newResumeFixture(t)
	var turn seam.GoalContinuationDecision
	var kickoffErr error
	effect, err := f.pauseAndResume(t, func(ctx context.Context, receipt seam.GoalReceipt) error {
		race := &boundaryRaceStore{Store: f.conversations, before: func() {
			var e error
			turn, e = f.store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: receipt.GoalID, BoundaryOperationID: "turn-op"})
			if e != nil {
				t.Errorf("turn boundary: %v", e)
			}
		}}
		kickoffErr = f.rt.ResumeKickoff(ctx, ctx, race, receipt, f.caller, syntheticChildRoute)
		return kickoffErr
	})
	if turn.DecisionID == "" || turn.Outcome != seam.GoalBoundaryContinueReady {
		t.Fatalf("the turn boundary did not decide first: %+v", turn)
	}
	var joined ResumeNotStarted
	if err != nil || !errors.As(kickoffErr, &joined) || !joined.Joined || !effect.Joined {
		t.Fatalf("Resume reply err=%v kickoff=%v effect=%+v, want success joined", err, kickoffErr, effect)
	}
	out := f.logs.String()
	if strings.Contains(out, "level=ERROR") {
		t.Fatalf("a Resume that joined the turn's continuation logged ERROR:\n%s", out)
	}
	line := `level=INFO msg="goal resume left the next step to a later continuation decision"`
	if !strings.Contains(out, line) || !strings.Contains(out, "decision_id="+string(turn.DecisionID)) || !strings.Contains(out, "continuation_command_id="+string(turn.ContinuationCommand)) {
		t.Fatalf("log omitted %s naming decision %s:\n%s", line, turn.DecisionID, out)
	}
	if d, _ := f.store.ResumeBoundaryDecision(context.Background(), f.created.GoalID, "resume"); d != nil {
		t.Fatalf("the Resume recorded its own decision too: %+v", d)
	}
}

// A Resume that meets the goal's turn still running (a pause does not end it) starts nothing second and
// reports success joined; the running turn decides the next step when it ends.
func TestResumeWhileTurnRunningJoinsIt(t *testing.T) {
	f := newResumeFixture(t)
	ctx := context.Background()
	route, revision, err := syntheticChildRoute(ctx, seam.GoalTarget{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.rt.ObserveCommandBoundary(ctx, ctx, f.conversations, f.created, f.caller, seam.WorkBindingIntent{}, &route, revision); err != nil {
		t.Fatal(err)
	}
	d, err := f.store.ResumeBoundaryDecision(ctx, f.created.GoalID, "create")
	if err != nil || d == nil || d.InboxBinding == nil {
		t.Fatalf("turn continuation decision=%+v err=%v", d, err)
	}
	capture, err := f.store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "turn-op", PrincipalID: "p", StandingAgentID: f.chat.StandingAgentID,
		ConversationID: f.chat.ConversationID, WorkRole: "primary"})
	if err != nil || !capture.Selected {
		t.Fatalf("turn capture=%+v err=%v", capture, err)
	}
	if err := f.store.RecordGoalContinuationAdmission(ctx, seam.GoalContinuationAdmission{GoalID: f.created.GoalID, DecisionID: d.DecisionID,
		InboxItemID: d.InboxBinding.InboxItemID, OperationID: "turn-op", ReceiptID: "turn-accept", GoalRevision: capture.Snapshot.GoalRevision}); err != nil {
		t.Fatal(err)
	}
	before, err := f.conversations.ReadPendingWakes(ctx, f.chat.StandingAgentID, f.chat.ConversationID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	var kickoffErr error
	effect, err := f.pauseAndResume(t, func(ctx context.Context, receipt seam.GoalReceipt) error {
		kickoffErr = f.rt.ResumeKickoff(ctx, ctx, f.conversations, receipt, f.caller, syntheticChildRoute)
		return kickoffErr
	})
	var joined ResumeNotStarted
	if err != nil || !errors.As(kickoffErr, &joined) || !joined.Joined || !effect.Joined {
		t.Fatalf("Resume reply err=%v kickoff=%v effect=%+v, want success joined", err, kickoffErr, effect)
	}
	after, err := f.conversations.ReadPendingWakes(ctx, f.chat.StandingAgentID, f.chat.ConversationID, 0, 10)
	if err != nil || len(after.Wakes) != len(before.Wakes) {
		t.Fatalf("pending wakes %d -> %d (%v): the Resume queued a second continuation", len(before.Wakes), len(after.Wakes), err)
	}
	out := f.logs.String()
	if strings.Contains(out, "level=ERROR") {
		t.Fatalf("a Resume that joined the running turn logged ERROR:\n%s", out)
	}
	if !strings.Contains(out, `level=INFO msg="goal resume continuation already running"`) || !strings.Contains(out, "running_operation_id=turn-op") {
		t.Fatalf("log omitted the running turn:\n%s", out)
	}
}
