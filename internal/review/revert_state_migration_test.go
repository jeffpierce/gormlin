package review

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// The revert control path writes these four states. Migration 43 refused all of
// them, so this protects the widened CHECK as a durable shared contract.
var revertStates = []string{"revert_queued", "reverting", "reverted", "revert_uncertain"}

func TestMigration63AcceptsRevertStatesAndKeepsRetainedRows(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(t.TempDir(), "review.db"))+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// One BEGIN per step, exactly as ledger.Migrate applies a registered step.
	apply := func(statements []string) {
		t.Helper()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range statements {
			if _, err := tx.Exec(statement); err != nil {
				_ = tx.Rollback()
				t.Fatalf("statement failed: %v\n%s", err, statement)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	apply(Migration().SQL)
	apply(ActionsMigration().SQL)

	insert := func(proposalID, state string) error {
		_, err := db.Exec(`INSERT INTO review_proposals(proposal_id,principal_id,run_id,task_id,attempt_id,operation_id,tool_call_id,
			request_digest,identity_json,intent,snapshot_json,state,revision,created_at,projection_json)
			VALUES(?,'p','run','task','attempt',?,'call','digest','{}','Exact change','{}',?,1,'2026-09-21T00:00:00Z','{}')`,
			proposalID, proposalID, state)
		return err
	}
	if err := insert("landed-one", "landed"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO review_actions(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,created_at,updated_at)
		VALUES('task-one','command-one','p','landed-one','digest','revert','{}','running','2026-09-21T00:00:00Z','2026-09-21T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	var beforeSequence int64
	if err := db.QueryRow(`SELECT sequence FROM review_proposals WHERE proposal_id='landed-one'`).Scan(&beforeSequence); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE review_proposals SET state='revert_queued' WHERE proposal_id='landed-one'`); err == nil {
		t.Fatal("migration 43 CHECK unexpectedly accepted a revert state; this test no longer proves the widening")
	}

	apply(RevertStateMigration().SQL)

	// The retained proposal, its exact sequence, and the referencing action row survive the rebuild.
	var afterSequence, actions int64
	if err := db.QueryRow(`SELECT sequence FROM review_proposals WHERE proposal_id='landed-one'`).Scan(&afterSequence); err != nil {
		t.Fatal(err)
	}
	if afterSequence != beforeSequence {
		t.Fatalf("proposal sequence changed: %d then %d", beforeSequence, afterSequence)
	}
	if err := db.QueryRow(`SELECT count(*) FROM review_actions WHERE proposal_id='landed-one'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != 1 {
		t.Fatalf("referencing review_actions row count %d", actions)
	}
	// Every revert state the control path writes is now accepted; an unknown one is still refused.
	for _, state := range revertStates {
		if _, err := db.Exec(`UPDATE review_proposals SET state=? WHERE proposal_id='landed-one'`, state); err != nil {
			t.Fatalf("state %q refused after migration 63: %v", state, err)
		}
	}
	if _, err := db.Exec(`UPDATE review_proposals SET state='reverted_maybe' WHERE proposal_id='landed-one'`); err == nil {
		t.Fatal("widened CHECK accepted an unknown state")
	}
	// AUTOINCREMENT continues past the copied rows rather than reusing a sequence.
	if err := insert("proposed-two", "proposed"); err != nil {
		t.Fatal(err)
	}
	var nextSequence int64
	if err := db.QueryRow(`SELECT sequence FROM review_proposals WHERE proposal_id='proposed-two'`).Scan(&nextSequence); err != nil {
		t.Fatal(err)
	}
	if nextSequence <= afterSequence {
		t.Fatalf("sequence reused: %d after %d", nextSequence, afterSequence)
	}
	var violations int64
	if err := db.QueryRow(`SELECT count(*) FROM pragma_foreign_key_check`).Scan(&violations); err != nil {
		t.Fatal(err)
	}
	if violations != 0 {
		t.Fatalf("foreign key violations after rebuild: %d", violations)
	}
}
