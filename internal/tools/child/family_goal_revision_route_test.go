package child

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type editedGoalLinker struct {
	current   seam.GoalExecutionSnapshot
	linked    bool
	activated bool
}

func (f *editedGoalLinker) LinkGoalChildOriginToParentOperation(_ context.Context, _, _ seam.OpaqueID) (seam.GoalExecutionSnapshot, bool, error) {
	f.linked = true
	return f.current, true, nil
}

func (f *editedGoalLinker) GoalExecutionForOperation(_ context.Context, operation seam.OpaqueID) (seam.GoalExecutionCaptureReply, error) {
	return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: seam.GoalExecutionSnapshot{OperationID: operation}}, nil
}

func (f *editedGoalLinker) SettleUnenrolledGoalChild(context.Context, seam.GoalExecutionSnapshot, seam.OpaqueID) error {
	return nil
}

func (f *editedGoalLinker) ActivateGoalChild(_ context.Context, _ seam.GoalExecutionSnapshot, _ seam.OpaqueID, publish func() error) error {
	f.activated = true
	return publish()
}

func TestSpawnHandlerAllowsLaterTodoRevision(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	priorDefault := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(priorDefault) })
	h, err := homes.Open(root, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	store := conversation.NewStore(h, logger)
	store.SetStandingAgentAuthority(config.NewAuthority(config.Defaults(), nil))
	if err := store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	target, err := store.EnsureStandingMain(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := store.OpenEndpoint(ctx, "family-test-host")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.CloseEndpoint(context.Background(), endpoint) })
	attached, err := store.ResumeConversation(ctx, seam.ResumeConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint},
		ConversationID:     target.ConversationID,
	})
	if err != nil || attached.Attachment == nil {
		t.Fatalf("open parent attachment: attachment=%+v err=%v", attached.Attachment, err)
	}

	parentRoute := testRouteModel("gpt-parent")
	operationID := seam.NewOpaqueID()
	commandID, messageID := seam.NewOpaqueID(), seam.NewOpaqueID()
	origin := seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{
		Endpoint: endpoint, AttachmentID: attached.Attachment.AttachmentID,
		AttachmentRevision: attached.Attachment.Revision, ConversationID: target.ConversationID,
	}}
	command := seam.SendCommand{
		CommandID: commandID, StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID,
		ConversationHeadID: target.HeadID, ExpectedConversationGeneration: target.Generation,
		MessageID: messageID, Origin: &origin, Input: seam.TextContent("spawn a child"),
	}
	accepted := seam.Accepted{
		Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: operationID,
			CreatedAt: time.Now().UTC(), ConfigRevision: seam.ConfigRevisionInt(7)},
		CommandID: commandID, ReceiptID: seam.NewOpaqueID(), MessageID: messageID,
		StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID,
		ConversationHeadID: target.HeadID, ExpectedConversationGeneration: target.Generation,
		SelectedBinding: parentRoute.BindingProjection(), SelectedRouteModel: &parentRoute,
		State: seam.AcceptanceAccepted,
	}
	if err := store.BeginDispatch(ctx, command, accepted); err != nil {
		t.Fatalf("admit accepted parent operation: %v", err)
	}
	store.SetWorkRouteModelValidators(
		func(context.Context, uint64, seam.RouteModelCoordinate) error { return nil },
		func(context.Context, uint64, seam.RouteModelCoordinate, seam.Accepted) error { return nil },
	)

	acceptedGoal := seam.GoalExecutionSnapshot{
		OperationID: operationID, GoalID: "goal-1", GoalRevision: 4, PrincipalID: endpoint.PrincipalID,
		StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID,
		WorkRole: "prime", CapturedAt: time.Now().UTC(),
	}
	linker := &editedGoalLinker{current: acceptedGoal}
	linker.current.GoalRevision++ // a todo edit moved the host's current revision
	messages := message.New(message.Config{Logger: logger})
	t.Cleanup(messages.Close)
	cfg := Config{
		Lifetime: ctx, Store: store, Messages: messages, GoalLinker: linker,
		ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{Revision: 7}, nil },
		QualifyRouteModel: func(_ context.Context, _ seam.ConfigRevision, intent seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			return testRouteModel(intent.VendorModelID), seam.UsageBindingMetadata{}, nil
		},
	}
	registry := tools.NewRegistry()
	registry.RegisterRich(Definition(), Handler(cfg))
	call := tools.ToolCall{ID: "spawn-call", Name: Definition().Name, Arguments: json.RawMessage(
		`{"action":"spawn","standing_agent_id":"agent:prime:main","title":"Child","input":"continue the work"}`)}
	execution := tools.ExecutionContext{
		OperationID: operationID, StandingAgentID: target.StandingAgentID,
		ToolCallID: call.ID, AcceptedOrigin: &origin, GoalExecution: &acceptedGoal,
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull},
	}
	result, err := registry.Run(tools.WithExecutionContext(ctx, execution), call)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("spawn route rendered refusal: %q", result.Content)
	}
	if !strings.Contains(result.Content, "work_origin_id") || !linker.linked || !linker.activated {
		t.Fatalf("spawn route did not render child admission: text=%q linked=%v activated=%v", result.Content, linker.linked, linker.activated)
	}
	if !strings.Contains(logs.String(), "cause=parent_goal_edited_after_acceptance") ||
		!strings.Contains(logs.String(), "receipt=true") {
		t.Fatalf("revision change was not logged with its receipt cause: %s", logs.String())
	}
}
