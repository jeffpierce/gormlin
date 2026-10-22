package goals

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func TestReadGoalWorkEvidenceDistinguishesEmptyFromRetainedWork(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "goal-evidence.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range []ledger.Migration{Migration(), AttributionRepairMigration(), AccountingMigration()} {
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.Exec(ctx, `INSERT INTO goals(goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,revision,created_at,updated_at) VALUES('g','p','a','{}','{}','active',1,?,?)`, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil, nil)
	empty, err := store.ReadGoalWorkEvidence(ctx, "p", "g")
	if err != nil || empty.CreatedAt.IsZero() || empty.Snapshots+empty.Memberships+empty.Unallocated+empty.ChildOrigins+empty.AttributionRepairs+empty.CompletionSnapshots+empty.Selections != 0 {
		t.Fatalf("fresh goal evidence should be known empty: %+v %v", empty, err)
	}
	tx, err = db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO goal_child_origins(work_origin_id,goal_id,goal_revision,state,linked_at) VALUES('child','g',1,'outstanding',?)`, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO goal_operation_selections(operation_id,principal_id,standing_agent_id,conversation_id,work_role,explicit_goal_id,explicit_goal_ids_json,reason,captured_at) VALUES('foreign-selection','other-principal','other-agent','other-chat','primary','','not-json','unrelated',?)`, stamp); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	withChild, err := store.ReadGoalWorkEvidence(ctx, "p", "g")
	if err != nil || withChild.ChildOrigins != 1 {
		t.Fatalf("retained child origin must make work evidence nonempty: %+v %v", withChild, err)
	}
	if _, err = store.ReadGoalWorkEvidence(ctx, "other-principal", "g"); err == nil {
		t.Fatal("a different principal must not read goal work evidence")
	}
}
