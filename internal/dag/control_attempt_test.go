package dag

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestControlDAGRefusesStaleAttemptBeforeCancelMutation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	l, err := ledger.Open(ctx, filepath.Join(root, "dag-control.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	state, bindingID := canaryProviderState(t)
	seed := config.Defaults().WithDataRoot(root)
	seed.Providers = &state
	authority, err := config.OpenAuthority(ctx, l, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	conversations := conversation.NewStore(l, nil)
	route, err := conversations.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := conversations.OpenEndpoint(ctx, "dag-control-test-host")
	if err != nil {
		t.Fatal(err)
	}
	defer conversations.CloseEndpoint(ctx, endpoint)
	opened, err := conversations.ResumeConversation(ctx, seam.ResumeConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "dag-control-open", Endpoint: endpoint},
		ConversationID:     route.Target.ConversationID,
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(StoreConfig{Ledger: l, Conversations: conversations, Configuration: authority, Lifetime: ctx})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := authority.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	create := seam.DAGCreateCommand{
		AttachmentCoordinate: seam.AttachmentCoordinate{
			Endpoint: endpoint, AttachmentID: opened.Attachment.AttachmentID,
			AttachmentRevision: opened.Attachment.Revision, ConversationID: route.Target.ConversationID,
		},
		CommandID: "dag-control-create", ExpectedHeadID: route.Target.HeadID,
		ExpectedGeneration: route.Target.Generation, ExpectedConfigRevision: snapshot.Revision,
		ParentBindingID: bindingID,
		Definition: seam.DAGDefinition{Title: "Control regression", Tasks: []seam.DAGTaskSpec{{
			Key: "task-one", Title: "One", StandingAgentID: route.Target.StandingAgentID,
			ModelBindingID: bindingID, Instructions: "run one",
		}}},
	}
	run, err := store.CreateDAG(ctx, create)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if count, err := store.Advance(ctx, run.RunID, 1); err != nil || count != 1 {
		t.Fatalf("advance: count=%d err=%v", count, err)
	}
	view, err := store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: run.RunID})
	if err != nil {
		t.Fatalf("readback: %v", err)
	}
	task := view.Run.Tasks[0]
	current := task.CurrentAttemptID
	if current == "" {
		t.Fatal("advance did not persist a current attempt")
	}
	before, err := store.PendingCancels(ctx, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 0 {
		t.Fatalf("unexpected pending cancels before control: %+v", before)
	}
	stale, err := store.ControlDAG(ctx, seam.DAGTaskCommand{
		Endpoint: endpoint, CommandID: "dag-stale-cancel", Action: "cancel",
		RunID: run.RunID, TaskID: task.TaskID, ExpectedAttemptID: "old-attempt",
	})
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeGenerationStale {
		t.Fatalf("stale cancel err=%v, want generation-stale typed refusal", err)
	}
	if stale.RunID != "" {
		t.Fatalf("stale mutation unexpectedly returned: %+v", stale)
	}
	after, err := store.PendingCancels(ctx, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 0 {
		t.Fatalf("stale attempt created cancellation: %+v", after)
	}
	unchanged, err := store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: run.RunID})
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Run.Tasks[0].CurrentAttemptID != current || unchanged.Run.Tasks[0].Attempts[0].CancelRequested {
		t.Fatalf("stale control mutated current attempt: %+v", unchanged.Run.Tasks[0])
	}
	cancelled, err := store.ControlDAG(ctx, seam.DAGTaskCommand{
		Endpoint: endpoint, CommandID: "dag-current-cancel", Action: "cancel",
		RunID: run.RunID, TaskID: task.TaskID, ExpectedAttemptID: current,
	})
	if err != nil {
		t.Fatalf("current cancel: %v", err)
	}
	if cancelled.Disposition != "cancel_requested" || cancelled.AttemptID != current {
		t.Fatalf("current cancel = %+v", cancelled)
	}
	pending, err := store.PendingCancels(ctx, run.RunID)
	if err != nil || len(pending) != 1 || pending[0].AttemptID != current {
		t.Fatalf("pending current cancellation = %+v, err=%v", pending, err)
	}
}
