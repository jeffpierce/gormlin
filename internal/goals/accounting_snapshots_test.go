package goals

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCompletionAccountingSnapshotsAreIdempotentAndAppendLateEvidence(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "goals.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range []ledger.Migration{Migration(), AccountingMigration()} {
		for _, statement := range migration.SQL {
			if _, err := tx.Exec(ctx, statement); err != nil {
				t.Fatalf("apply %s schema: %v", migration.Name, err)
			}
		}
	}
	created := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.Exec(ctx, `INSERT INTO goals(goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,revision,created_at,updated_at) VALUES('g','p','a','{}','{}','completed',2,?,?)`, created, created); err != nil {
		t.Fatal(err)
	}
	receipt := seam.GoalReceipt{ReceiptID: "receipt", CommandID: "complete-command", GoalID: "g", Revision: 2, Action: seam.GoalComplete, State: seam.GoalCompleted, CreatedAt: time.Now().UTC()}
	receiptJSON, _ := json.Marshal(receipt)
	if _, err = tx.Exec(ctx, `INSERT INTO goal_commands(command_id,digest,goal_id,receipt_id,receipt_json,created_at) VALUES(?,?,?,?,?,?)`, "complete-command", "digest", "g", "receipt", string(receiptJSON), created); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil, nil)
	first, err := store.AppendGoalAccountingSnapshot(ctx, seam.GoalAccountingSnapshot{GoalID: "g", CompletionReceiptID: "receipt", GoalRevision: 2, EvidenceFingerprint: "initial", State: "provisional", Accounting: seam.GoalAccountingView{Coverage: "partial"}})
	if err != nil {
		t.Fatal(err)
	}
	retry, err := store.AppendGoalAccountingSnapshot(ctx, seam.GoalAccountingSnapshot{GoalID: "g", CompletionReceiptID: "receipt", GoalRevision: 2, EvidenceFingerprint: "initial", State: "provisional", Accounting: seam.GoalAccountingView{Coverage: "complete"}})
	if err != nil {
		t.Fatal(err)
	}
	if retry.SnapshotID != first.SnapshotID || retry.Accounting.Coverage != "partial" {
		t.Fatalf("idempotent retry replaced immutable snapshot: first=%#v retry=%#v", first, retry)
	}
	late, err := store.AppendGoalAccountingSnapshot(ctx, seam.GoalAccountingSnapshot{GoalID: "g", CompletionReceiptID: "receipt", GoalRevision: 2, EvidenceFingerprint: "late-evidence", State: "settled", Accounting: seam.GoalAccountingView{Coverage: "complete"}})
	if err != nil {
		t.Fatal(err)
	}
	if late.SnapshotID == first.SnapshotID || late.PreviousSnapshotID != first.SnapshotID || late.Accounting.Coverage != "complete" {
		t.Fatalf("late evidence did not append and link: %#v", late)
	}
}
