package conversation

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPendingTitleDerivesOnceAndSameTextRenameLocksIt(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "titles.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE conversation_metadata (conversation_id TEXT PRIMARY KEY,title TEXT NOT NULL,title_source TEXT NOT NULL,metadata_revision INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO conversation_metadata VALUES('pending','New conversation','pending',1)`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	tx, err = l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := setPendingInputTitleTx(ctx, tx, "pending", seam.TextContent("  Fix the title   from first input. Details follow."))
	if err != nil || !changed {
		t.Fatalf("first pending title update = %v, %v", changed, err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var title, source string
	var revision int64
	read, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = read.QueryRow(ctx, `SELECT title,title_source,metadata_revision FROM conversation_metadata WHERE conversation_id='pending'`).Scan(&title, &source, &revision); err != nil {
		t.Fatal(err)
	}
	if err = read.Close(); err != nil {
		t.Fatal(err)
	}
	if title != "Fix the title from first input" || source != "derived" || revision != 2 {
		t.Fatalf("derived title/source/revision = %q/%q/%d", title, source, revision)
	}
	tx, err = l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changed, err = setManualTitleTx(ctx, tx, "pending", revision, title)
	if err != nil || !changed {
		t.Fatalf("same-title manual rename = %v, %v", changed, err)
	}
	changed, err = setPendingInputTitleTx(ctx, tx, "pending", seam.TextContent("A later attempt must not replace this."))
	if err != nil || changed {
		t.Fatalf("manual rename did not lock title: changed=%v err=%v", changed, err)
	}
	changed, err = setPendingInputTitleTx(ctx, tx, "pending", seam.TextContent("Matching title must still be locked."))
	if err != nil || changed {
		t.Fatalf("same-text manual rename lost provenance: changed=%v err=%v", changed, err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if firstInputTitle(seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, Text: "ignore"}}}) != "" {
		t.Fatal("non-text content produced a title")
	}
}

func TestDispatchTitleUsesHumanInboxContentNotHostLabel(t *testing.T) {
	actual := seam.TextContent("Please fix the inbox title from my request.")
	cmd := seam.SendCommand{Input: seam.InboxContent([]seam.InboxItem{{
		ItemID: "item-1", Origin: "agent", SourceRef: "26c154", Content: actual,
	}}), InboxBatch: []seam.InboxItem{{
		ItemID: "item-1", Origin: "agent", SourceRef: "26c154", Content: actual,
	}}}
	if got := firstInputTitle(dispatchTitleInput(cmd)); got != "" {
		t.Fatalf("non-human inbox source derived a title from wrapper: %q", got)
	}
	cmd.InboxBatch = append(cmd.InboxBatch, seam.InboxItem{ItemID: "operator-1", Origin: "operator", Content: actual})
	if got := firstInputTitle(dispatchTitleInput(cmd)); got != "Please fix the inbox title from my request" {
		t.Fatalf("human inbox title = %q", got)
	}
}
