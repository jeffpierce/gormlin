package goalruntime

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type attributionReaders struct {
	sources  map[seam.OpaqueID]seam.GoalChildWorkSource
	attempts map[seam.OpaqueID]seam.OpaqueID
}

func (r attributionReaders) ReadGoalChildAttributionSource(_ context.Context, _, origin seam.OpaqueID) (seam.GoalChildWorkSource, error) {
	source, ok := r.sources[origin]
	if !ok {
		return source, errors.New("source missing")
	}
	return source, nil
}

func (r attributionReaders) AttemptsByID(context.Context, []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return nil, nil
}

func (r attributionReaders) AttemptsByOperation(_ context.Context, operation seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	id := r.attempts[operation]
	if id == "" {
		return nil, nil
	}
	return []seam.UsageAttemptView{{Attribution: seam.UsageAttribution{OperationID: operation, AttemptID: id}}}, nil
}

func TestAttributionRecoveryRepairsEarlierDescendantInSameStartup(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "goal-attribution.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range []ledger.Migration{goals.Migration(), goals.AttributionRepairMigration()} {
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(ctx, statement); err != nil {
				t.Fatalf("apply %s schema: %v", migration.Name, err)
			}
		}
	}
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO goals(goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,revision,created_at,updated_at) VALUES('g','p','a','{}','{"objective":"test"}','completed',1,?,?)`, []any{stamp, stamp}},
		{`INSERT INTO goal_commands(command_id,digest,goal_id,receipt_id,receipt_json,created_at) VALUES('cmd','digest','g','receipt','{}',?)`, []any{stamp}},
		{`INSERT INTO goal_revisions(goal_id,revision,command_id,spec_json,state,created_at) VALUES('g',1,'cmd','{"objective":"test"}','completed',?)`, []any{stamp}},
		{`INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at) VALUES('root-op','g',1,'p','a','root-chat','primary','','','{"objective":"test"}',?)`, []any{stamp}},
		{`INSERT INTO goal_child_origins(work_origin_id,goal_id,goal_revision,parent_operation_id,state,linked_at) VALUES('a-descendant','g',1,'child-op','completed',?)`, []any{stamp}},
		{`INSERT INTO goal_child_origins(work_origin_id,goal_id,goal_revision,parent_operation_id,state,linked_at) VALUES('z-child','g',1,'root-op','completed',?)`, []any{stamp}},
		{`INSERT INTO goal_operation_selections(operation_id,principal_id,standing_agent_id,conversation_id,work_role,explicit_goal_id,explicit_goal_ids_json,reason,captured_at) VALUES('child-op','p','a','child-chat','delegated','','[]','no_active_goal',?)`, []any{stamp}},
	} {
		if _, err = tx.Exec(ctx, statement.query, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}

	store := goals.NewStore(db, nil, nil)
	runtime := New(store, nil)
	readers := attributionReaders{
		sources: map[seam.OpaqueID]seam.GoalChildWorkSource{
			"z-child":      {WorkOriginID: "z-child", ParentOperationID: "root-op", OperationID: "child-op", PrincipalID: "p", ProducerStandingAgentID: "main", ConversationID: "child-chat", Target: seam.ConversationCoordinate{ConversationID: "child-chat", StandingAgentID: "clock1"}, OriginKind: "child"},
			"a-descendant": {WorkOriginID: "a-descendant", ParentOperationID: "child-op", ParentWorkOriginID: "z-child", OperationID: "grandchild-op", PrincipalID: "p", ProducerStandingAgentID: "clock1", ConversationID: "grandchild-chat", Target: seam.ConversationCoordinate{ConversationID: "grandchild-chat", StandingAgentID: "clock2"}, OriginKind: "child"},
		},
		attempts: map[seam.OpaqueID]seam.OpaqueID{"child-op": "attempt-child", "grandchild-op": "attempt-grandchild"},
	}
	runtime.SetUsageReader(readers)
	runtime.SetGoalChildAttributionSourceReader(readers)
	if err = runtime.ReconcileUsageAttribution(ctx, 1); err != nil {
		t.Fatal(err)
	}
	assertAttributionCounts(t, db, 3, 2, 3)
	assertRecoveredGoalLineage(t, db)
	if err = runtime.ReconcileUsageAttribution(ctx, 1); err != nil {
		t.Fatal(err)
	}
	assertAttributionCounts(t, db, 3, 2, 3)
	assertRecoveredGoalLineage(t, db)
}

func assertRecoveredGoalLineage(t *testing.T, db *ledger.Ledger) {
	t.Helper()
	tx, err := db.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	for _, want := range []struct {
		operation, owner, conversation, role, parent, origin string
	}{
		{"root-op", "a", "root-chat", "primary", "", ""},
		{"child-op", "a", "child-chat", "delegated", "root-op", "z-child"},
		{"grandchild-op", "a", "grandchild-chat", "delegated", "child-op", "a-descendant"},
	} {
		var owner, conversation, role, parent, origin string
		if err = tx.QueryRow(context.Background(), `SELECT standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id FROM goal_operation_snapshots WHERE operation_id=?`, want.operation).
			Scan(&owner, &conversation, &role, &parent, &origin); err != nil {
			t.Fatal(err)
		}
		if owner != want.owner || conversation != want.conversation || role != want.role || parent != want.parent || origin != want.origin {
			t.Fatalf("snapshot %s has owner=%s conversation=%s role=%s parent=%s origin=%s; want %+v", want.operation, owner, conversation, role, parent, origin, want)
		}
	}
}

func assertAttributionCounts(t *testing.T, db *ledger.Ledger, snapshots, memberships, repairs int) {
	t.Helper()
	tx, err := db.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var snapshotCount, membershipCount, repairCount int
	if err = tx.QueryRow(context.Background(), "SELECT count(*) FROM goal_operation_snapshots").Scan(&snapshotCount); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(context.Background(), "SELECT count(*) FROM goal_usage_memberships").Scan(&membershipCount); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(context.Background(), "SELECT count(*) FROM goal_usage_attribution_repairs").Scan(&repairCount); err != nil {
		t.Fatal(err)
	}
	if snapshotCount != snapshots || membershipCount != memberships || repairCount != repairs {
		t.Fatalf("snapshots=%d memberships=%d repairs=%d, want %d/%d/%d", snapshotCount, membershipCount, repairCount, snapshots, memberships, repairs)
	}
}
