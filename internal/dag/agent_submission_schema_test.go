package dag

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAgentSubmissionMigrationPreservesPriorAttachmentAndChildReferences(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "migration.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	conversations := conversation.NewStore(l, nil)
	route, err := conversations.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := conversations.OpenEndpoint(ctx, "migration-source")
	if err != nil {
		t.Fatal(err)
	}
	defer conversations.CloseEndpoint(ctx, endpoint)
	opened, err := conversations.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "migration-open", Endpoint: endpoint}, ConversationID: route.Target.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// Exercise the actual prior schema and actual migration statements in the
	// same SQLite engine, retaining both inbound and outbound foreign keys.
	oldSchema := strings.Replace(dagMigration().SQL[2], "CREATE TABLE dag_runs", "CREATE TABLE prior_jobs_runs", 1)
	if _, err = tx.Exec(ctx, oldSchema); err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO prior_jobs_runs(run_id,sequence,principal_id,endpoint_json,attachment_id,attachment_revision,parent_conversation_id,parent_standing_agent_id,parent_head_id,parent_generation,parent_binding_json,definition_digest,definition_json,title,state,revision,command_id,command_digest,created_at)
 VALUES('prior',1,?,'{}',?,?,?,?,?,?,'{}','digest','{}','prior job','pending',1,'prior-command','command-digest',?)`, string(endpoint.PrincipalID), string(opened.Attachment.AttachmentID), opened.Attachment.Revision, string(route.Target.ConversationID), string(route.Target.StandingAgentID), string(route.Target.HeadID), route.Target.Generation, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE prior_jobs_child(run_id TEXT NOT NULL REFERENCES prior_jobs_runs(run_id))`); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO prior_jobs_child VALUES('prior')`); err != nil {
		t.Fatal(err)
	}
	for _, statement := range agentSubmissionMigration().SQL {
		if _, err = tx.Exec(ctx, strings.ReplaceAll(statement, "dag_runs", "prior_jobs_runs")); err != nil {
			t.Fatalf("migration statement %q: %v", statement, err)
		}
	}
	var attachment, child string
	if err = tx.QueryRow(ctx, `SELECT r.attachment_id,c.run_id FROM prior_jobs_runs r JOIN prior_jobs_child c ON c.run_id=r.run_id`).Scan(&attachment, &child); err != nil || attachment != string(opened.Attachment.AttachmentID) || child != "prior" {
		t.Fatalf("existing source changed: attachment=%q child=%q err=%v", attachment, child, err)
	}
	if _, err = tx.Exec(ctx, `UPDATE prior_jobs_runs SET attachment_id=NULL WHERE run_id='prior'`); err != nil {
		t.Fatalf("accepted agent source remains attachment-gated: %v", err)
	}
	rows, err := tx.Query(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("migration damaged an inbound/outbound foreign key")
	}
}
