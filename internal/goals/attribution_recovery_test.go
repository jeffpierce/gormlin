package goals

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRepairChildAttributionAppendsProvenanceAndPreservesSelection(t *testing.T) {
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
	for _, migration := range []ledger.Migration{Migration(), AttributionRepairMigration()} {
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(ctx, statement); err != nil {
				t.Fatalf("apply %s schema: %v", migration.Name, err)
			}
		}
	}
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.Exec(ctx, `INSERT INTO goals(goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,revision,created_at,updated_at) VALUES('g','p','a','{}','{}','completed',1,?,?)`, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO goal_commands(command_id,digest,goal_id,receipt_id,receipt_json,created_at) VALUES('rev-command','digest','g','rev-receipt','{}',?)`, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO goal_revisions(goal_id,revision,command_id,spec_json,state,created_at) VALUES('g',1,'rev-command','{}','completed',?)`, stamp); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at) VALUES('parent-op','g',1,'p','a','main','primary','','','{}',?)`, []any{stamp}},
		{`INSERT INTO goal_child_origins(work_origin_id,goal_id,goal_revision,parent_operation_id,state,linked_at) VALUES('child-origin','g',1,'parent-op','completed',?)`, []any{stamp}},
		{`INSERT INTO goal_operation_selections(operation_id,principal_id,standing_agent_id,conversation_id,work_role,explicit_goal_id,explicit_goal_ids_json,reason,captured_at) VALUES('child-op','p','a','child-chat','delegated','','[]','no_active_goal',?)`, []any{stamp}},
	} {
		if _, err = tx.Exec(ctx, statement.query, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil, nil)
	candidate := seam.GoalChildAttributionCandidate{GoalID: "g", GoalRevision: 1, PrincipalID: "p", StandingAgentID: "a", WorkOriginID: "child-origin", ParentOperationID: "parent-op", ParentSnapshotFound: true, ParentSnapshotValid: true}
	source := seam.GoalChildWorkSource{WorkOriginID: "child-origin", ParentOperationID: "parent-op", OperationID: "child-op", PrincipalID: "p",
		ProducerStandingAgentID: "producer-agent", ConversationID: "child-chat", Target: seam.ConversationCoordinate{ConversationID: "child-chat", StandingAgentID: "child-agent"}, OriginKind: "child"}
	for i := 0; i < 2; i++ {
		productive, recordErr := store.RecordGoalUsageAttributionRepair(ctx, seam.GoalUsageAttributionRepair{Candidate: candidate, Source: source, AttemptID: "attempt", Disposition: "attributed", ObservedAt: time.Now().UTC()})
		if recordErr != nil {
			t.Fatal(recordErr)
		}
		if productive != (i == 0) {
			t.Fatalf("repair %d productive=%t, want %t", i, productive, i == 0)
		}
	}
	var reason string
	readTx, err := db.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer readTx.Close()
	if err = func() error {
		if err := readTx.QueryRow(ctx, `SELECT reason FROM goal_operation_selections WHERE operation_id='child-op'`).Scan(&reason); err != nil {
			return err
		}
		var membershipCount, repairCount, snapshotCount int
		if err := readTx.QueryRow(ctx, `SELECT count(*) FROM goal_usage_memberships WHERE attempt_id='attempt' AND goal_id='g' AND goal_revision=1 AND work_role='delegated'`).Scan(&membershipCount); err != nil {
			return err
		}
		if err := readTx.QueryRow(ctx, `SELECT count(*) FROM goal_usage_attribution_repairs`).Scan(&repairCount); err != nil {
			return err
		}
		if err := readTx.QueryRow(ctx, `SELECT count(*) FROM goal_operation_snapshots WHERE operation_id='child-op'`).Scan(&snapshotCount); err != nil {
			return err
		}
		if membershipCount != 1 || repairCount != 1 || snapshotCount != 1 {
			t.Fatalf("membership=%d repairs=%d repairedSnapshots=%d", membershipCount, repairCount, snapshotCount)
		}
		return nil
	}(); err != nil {
		t.Fatal(err)
	}
	if reason != "no_active_goal" {
		t.Fatalf("legacy selection was rewritten: %q", reason)
	}
}
