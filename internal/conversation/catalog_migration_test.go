package conversation

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCatalogMigrationPreservesLegacyRows(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range migrationSQL {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for _, statement := range []string{
		`INSERT INTO conversations VALUES('legacy-conversation','agent:prime:main','2026-09-17T01:00:00Z')`,
		`INSERT INTO conversation_heads VALUES('legacy-conversation','legacy-head',2,'2026-09-17T01:02:00Z','legacy-message')`,
		`INSERT INTO messages VALUES('legacy-message','legacy-conversation',2,'assistant','{"blocks":[]}','2026-09-17T01:02:00Z')`,
		`INSERT INTO operations VALUES('legacy-op','legacy-command','legacy-conversation','legacy-message','completed','2026-09-17T01:00:00Z','2026-09-17T01:02:00Z',1)`,
		`INSERT INTO receipts VALUES('legacy-receipt','legacy-op','{"unaltered": "legacy bytes"}','completed','2026-09-17T01:02:00Z')`,
	} {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, statement := range catalogMigrationSQL {
		if _, err = tx.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var id, head, root, receipt string
	var generation, parentCount int
	if err = db.QueryRow(`SELECT c.conversation_id,h.head_id,h.generation,m.root_conversation_id,m.parent_conversation_id IS NOT NULL FROM conversations c JOIN conversation_heads h USING(conversation_id) JOIN conversation_metadata m USING(conversation_id)`).Scan(&id, &head, &generation, &root, &parentCount); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(`SELECT receipt_json FROM receipts WHERE receipt_id='legacy-receipt'`).Scan(&receipt); err != nil {
		t.Fatal(err)
	}
	if id != "legacy-conversation" || root != id || head != "legacy-head" || generation != 2 || parentCount != 0 || receipt != `{"unaltered": "legacy bytes"}` {
		t.Fatal("migration changed legacy identity, head, ancestry or receipt")
	}
}

func TestStandingRouteRejectsTrueLegacyAmbiguity(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "ambiguous.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for range 2 {
		if _, err = createRootTx(ctx, tx, seam.OpaqueID(StandingAgentID), "Legacy root"); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	_, err = NewStore(l, nil).EnsureStandingRoute(ctx)
	var conflict *StandingConflictError
	if !errors.As(err, &conflict) || len(conflict.ConversationIDs) != 2 {
		t.Fatalf("wanted true legacy ambiguity, got %v", err)
	}
	r, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var count int
	if err = r.QueryRow(ctx, `SELECT count(*) FROM standing_routes`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("ambiguous initialization chose a winner: %d %v", count, err)
	}
}
