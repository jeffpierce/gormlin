package goals

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	goalstore "github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestGoalToolDetailReassemblesSingleRecordBeyondLegacyResponseBound(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "history-wire.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, migration := range []ledger.Migration{goalstore.Migration(), goalstore.AccountingMigration(), goalstore.RecoveryMigration()} {
		for _, statement := range migration.SQL {
			if _, err := tx.Exec(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO goals(goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,revision,created_at,updated_at) VALUES('g','principal-1','agent-1','{}','{"objective":"retained scope"}','completed',7,'2026-10-17T00:00:00Z','2026-10-17T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := json.Marshal(seam.GoalAccountingSnapshot{SnapshotID: "snapshot", GoalID: "g", GoalRevision: 7,
		Accounting: seam.GoalAccountingView{Reason: strings.Repeat("nested retained evidence 🟦 ", 10000)}})
	if _, err := tx.Exec(ctx, `INSERT INTO goal_completion_accounting_snapshots(snapshot_id,goal_id,completion_receipt_id,goal_revision,evidence_fingerprint,state,created_at,accounting_json,snapshot_json) VALUES('snapshot','g','receipt',7,'fp','settled','2026-10-17T00:00:00Z','{}',?)`, string(snapshot)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	exec := toolContext()
	exec.GoalAuthority = goalstore.NewStore(db, nil, nil)
	ctx = tools.WithExecutionContext(ctx, exec)
	query := seam.GoalHistoryReadQuery{Section: seam.GoalHistoryAccounting, MaxBytes: 4096, Limit: 1}
	var assembled []byte
	seen := map[string]bool{}
	for {
		arguments, _ := json.Marshal(map[string]any{"action": "read", "view": "detail", "goal_id": "g", "history": query})
		result, err := Handler()(ctx, tools.ToolCall{ID: "history-read", Arguments: arguments})
		if err != nil || result.IsError || len(result.Content) > query.MaxBytes {
			t.Fatalf("real goal handler hit its response bound or exceeded owner budget: %d bytes, %v", len(result.Content), err)
		}
		var reply seam.GoalReadReply
		if err := json.Unmarshal([]byte(result.Content), &reply); err != nil || reply.History == nil || len(reply.Goals) != 0 {
			t.Fatal("tool failed to carry the one canonical history reply")
		}
		for _, record := range reply.History.Records {
			if record.Fragment != nil {
				if record.Fragment.OffsetBytes != len(assembled) {
					t.Fatal("handler pagination lost a fragment")
				}
				assembled = append(assembled, []byte(record.Fragment.Text)...)
			} else {
				assembled = append(assembled, record.JSON...)
			}
		}
		if reply.History.Complete {
			break
		}
		if reply.History.NextCursor == "" || seen[reply.History.NextCursor] {
			t.Fatal("tool history did not supply an advancing continuation")
		}
		query.Cursor, seen[reply.History.NextCursor] = reply.History.NextCursor, true
	}
	if len(snapshot) <= 128<<10 || string(assembled) != string(snapshot) {
		t.Fatal("record larger than the old family bound was not completely retrieved")
	}
}
