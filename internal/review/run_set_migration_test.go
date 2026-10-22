package review

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestRunSetMigrationPreservesRowsActionsAndSequenceWatermark(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(t.TempDir(), "run-review.db"))+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	apply := func(statements []string) {
		t.Helper()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		for _, statement := range statements {
			if _, err = tx.Exec(statement); err != nil {
				t.Fatalf("migration: %v\n%s", err, statement)
			}
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	apply(Migration().SQL)
	apply(ActionsMigration().SQL)
	apply(RevertStateMigration().SQL)
	insert := `INSERT INTO review_proposals(sequence,proposal_id,principal_id,run_id,task_id,attempt_id,operation_id,tool_call_id,
	 request_digest,identity_json,intent,snapshot_json,state,revision,created_at,projection_json)
	 VALUES(?,?,'principal','run','task','attempt',?,'call','digest','{ "actual": "identity" }','Exact change','{ "bytes": "retained" }','landed',7,'2026-10-18T00:00:00Z','{ "projection": true }')`
	if _, err = db.Exec(insert, 3, "retained", "retained-op"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(insert, 90, "deleted", "deleted-op"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`DELETE FROM review_proposals WHERE proposal_id='deleted'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO review_actions(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,receipt_json,error,created_at,updated_at)
	 VALUES('action','command','principal','retained','digest','approve','{ "command": 1 }','uncertain','{ "commit": "actual" }','precise cause','created','updated')`); err != nil {
		t.Fatal(err)
	}
	read := func(query string) string {
		t.Helper()
		var result string
		if err := db.QueryRow(query).Scan(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	proposalQuery := `SELECT json_array(sequence,proposal_id,principal_id,run_id,task_id,attempt_id,operation_id,tool_call_id,request_digest,identity_json,intent,snapshot_json,state,revision,created_at,projection_json) FROM review_proposals WHERE proposal_id='retained'`
	actionQuery := `SELECT json_array(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,receipt_json,error,created_at,updated_at) FROM review_actions WHERE task_id='action'`
	beforeProposal, beforeAction := read(proposalQuery), read(actionQuery)
	apply(RunSetMigration().SQL)
	if read(proposalQuery) != beforeProposal || read(actionQuery) != beforeAction {
		t.Fatal("origin migration rewrote retained worker/action bytes")
	}
	if _, err = db.Exec(`INSERT INTO review_proposals(proposal_id,principal_id,run_id,request_digest,identity_json,intent,snapshot_json,state,revision,created_at,origin_kind,origin_json)
	 VALUES('aggregate','principal','run','digest','{}','Whole run','{}','proposed',1,'now','run_review_set','{"kind":"run_review_set"}')`); err != nil {
		t.Fatal(err)
	}
	var sequence int
	if err = db.QueryRow(`SELECT sequence FROM review_proposals WHERE proposal_id='aggregate'`).Scan(&sequence); err != nil || sequence <= 90 {
		t.Fatalf("deleted-row AUTOINCREMENT watermark lost: %d %v", sequence, err)
	}
	if _, err = db.Exec(`UPDATE review_proposals SET task_id='fabricated-worker' WHERE proposal_id='aggregate'`); err == nil {
		t.Fatal("aggregate accepted a fake worker coordinate")
	}
	var violations int
	if err = db.QueryRow(`SELECT count(*) FROM pragma_foreign_key_check`).Scan(&violations); err != nil || violations != 0 {
		t.Fatalf("retained action FK changed: %d %v", violations, err)
	}
	var indexes int
	if err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='index' AND name IN('review_proposals_run','review_actions_queue')`).Scan(&indexes); err != nil || indexes != 2 {
		t.Fatalf("retained indexes missing: %d %v", indexes, err)
	}
}
