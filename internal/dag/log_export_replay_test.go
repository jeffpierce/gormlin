package dag

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestExportDAGLogReplaysCommittedReceiptBeforeFreshCapture(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	l, err := ledger.Open(ctx, filepath.Join(root, "export.db"), nil)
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
	endpoint, err := conversations.OpenEndpoint(ctx, "dag-export-test-host")
	if err != nil {
		t.Fatal(err)
	}
	defer conversations.CloseEndpoint(ctx, endpoint)
	opened, err := conversations.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "export-open", Endpoint: endpoint}, ConversationID: route.Target.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	objectsStore := &objects.Store{Root: filepath.Join(root, "objects")}
	store, err := NewStore(StoreConfig{Ledger: l, Conversations: conversations, Configuration: authority, Lifetime: ctx, Objects: objectsStore})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := authority.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.CreateDAG(ctx, seam.DAGCreateCommand{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: opened.Attachment.AttachmentID, AttachmentRevision: opened.Attachment.Revision, ConversationID: route.Target.ConversationID}, CommandID: "export-create", ExpectedHeadID: route.Target.HeadID, ExpectedGeneration: route.Target.Generation, ExpectedConfigRevision: snapshot.Revision, ParentBindingID: bindingID, Definition: seam.DAGDefinition{Title: "Export regression", Tasks: []seam.DAGTaskSpec{{Key: "task-one", Title: "One", StandingAgentID: route.Target.StandingAgentID, ModelBindingID: bindingID, Instructions: "run one"}}}})
	if err != nil {
		t.Fatal(err)
	}
	command := seam.DAGLogExportCommand{Endpoint: endpoint, CommandID: "export-log", RunID: created.RunID, ExpectedRunRevision: 1}
	view, err := store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: created.RunID})
	if err != nil || view.Run == nil || len(view.Run.Tasks) != 1 {
		t.Fatalf("read task for export fixture: view=%+v err=%v", view.Run, err)
	}
	attemptID := seam.OpaqueID("export-attempt")
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO dag_attempts(attempt_id,run_id,task_id,ordinal,state,work_origin_id,child_json,child_receipt_id,config_revision,operation_id,cancel_requested,cancel_response,reason,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, string(attemptID), string(created.RunID), string(view.Run.Tasks[0].TaskID), 1, "completed", nil, nil, nil, snapshot.Revision, "export-operation", 0, "", "", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO dag_logs(run_id,sequence,task_id,attempt_id,event,reason,created_at,command_id,receipt_id) VALUES(?,?,?,?,?,?,?,?,?)`, string(created.RunID), 2, "", string(attemptID), "attempt_completed", "", time.Now().UTC().Format(time.RFC3339Nano), "", ""); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	first, err := store.ExportDAGLog(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(first.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(first.Path); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"operation_id":"export-operation"`) {
		t.Fatalf("export omitted operation provenance for empty-task log: %s", string(raw))
	}
	tx, err = l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_runs SET revision=revision+1 WHERE run_id=?", string(created.RunID)); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ExportDAGLog(ctx, command); err == nil {
		t.Fatal("missing committed export object was accepted or regenerated")
	}
	if _, err = os.Stat(first.Path); !os.IsNotExist(err) {
		t.Fatalf("missing object was recreated: stat error=%v", err)
	}
	if err = os.MkdirAll(filepath.Dir(first.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(first.Path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	replayed, err := store.ExportDAGLog(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if !replayed.Replayed || replayed.ReceiptID != first.ReceiptID || replayed.Digest != first.Digest || replayed.RunRevision != first.RunRevision {
		t.Fatalf("replay=%+v first=%+v", replayed, first)
	}
	var count int
	readTx, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer readTx.Close()
	if err = readTx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_log_exports WHERE principal_id=? AND command_id=?", string(endpoint.PrincipalID), string(command.CommandID)).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("export manifest count=%d, want 1", count)
	}
}
