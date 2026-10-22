package goalruntime

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type stopCanceler struct{ operations []seam.OpaqueID }

func (c *stopCanceler) Cancel(_ context.Context, operation seam.OpaqueID) (seam.CancelOutcome, error) {
	c.operations = append(c.operations, operation)
	return seam.CancelEffectUncertain, nil
}

type stopOperationStates map[seam.OpaqueID]seam.GoalOperationState

func (s stopOperationStates) ReadGoalOperationState(_ context.Context, _, operation seam.OpaqueID) (seam.GoalOperationState, error) {
	return s[operation], nil
}

func TestStopCancelsCapturedPrimaryAndRetainsChildStopScope(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "goal-stop.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	applyGoalSchema(t, ctx, db)
	seedStopGoal(t, ctx, db)

	cancel := &stopCanceler{}
	runtime := New(goals.NewStore(db, nil, nil), cancel)
	runtime.SetGoalOperationStateReader(stopOperationStates{
		"primary-active":    {Known: true, State: "accepted"},
		"primary-uncertain": {Known: true, State: "uncertain"},
		"primary-finished":  {Known: true, Terminal: true, State: "completed"},
	})
	var stoppedChildren []seam.GoalChildOriginReference
	runtime.SetChildStopper(func(_ context.Context, _ seam.OpaqueID, children []seam.GoalChildOriginReference) error {
		stoppedChildren = append(stoppedChildren, children...)
		return nil
	})

	receipt, err := runtime.ApplyGoal(ctx, seam.GoalCommand{
		SchemaVersion: seam.SchemaGoalsApply, CommandID: "stop-command", Action: seam.GoalStop,
		GoalID: "goal", GoalRevision: 1,
	}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cancel.operations, []seam.OpaqueID{"primary-active", "primary-uncertain"}) {
		t.Fatalf("primary cancellation targets = %v", cancel.operations)
	}
	if !reflect.DeepEqual(stoppedChildren, []seam.GoalChildOriginReference{{WorkOriginID: "child-origin", ParentOperationID: "primary-active", State: "outstanding"}}) {
		t.Fatalf("child stop scope = %+v", stoppedChildren)
	}
	if len(receipt.OperationRefs) != 3 || receipt.OperationRefs[0].OperationID != "primary-active" || receipt.OperationRefs[1].OperationID != "primary-finished" || receipt.OperationRefs[2].OperationID != "primary-uncertain" {
		t.Fatalf("receipt primary refs = %+v", receipt.OperationRefs)
	}
	view, err := runtime.ReadGoal(ctx, seam.GoalReadQuery{GoalID: "goal", PrincipalID: "principal", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Goals) != 1 {
		t.Fatalf("read returned %d goals", len(view.Goals))
	}
	states := make(map[seam.OpaqueID]string)
	for _, observation := range view.Goals[0].Cancellations {
		states[observation.OperationID] = observation.State
	}
	if states["primary-finished"] != "already_terminal" || states["primary-active"] != string(seam.CancelEffectUncertain) || states["primary-uncertain"] != string(seam.CancelEffectUncertain) {
		t.Fatalf("cancellation observations = %v", states)
	}
}

func applyGoalSchema(t *testing.T, ctx context.Context, db *ledger.Ledger) {
	t.Helper()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, migration := range []ledger.Migration{goals.Migration(), goals.AccountingMigration()} {
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func seedStopGoal(t *testing.T, ctx context.Context, db *ledger.Ledger) {
	t.Helper()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	statements := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO goals(goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,revision,created_at,updated_at) VALUES('goal','principal','agent','{}','{"objective":"test"}','active',1,?,?)`, []any{stamp, stamp}},
		{`INSERT INTO goals(goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,revision,created_at,updated_at) VALUES('other-goal','principal','agent','{}','{"objective":"other"}','active',1,?,?)`, []any{stamp, stamp}},
		{`INSERT INTO goal_commands(command_id,digest,goal_id,receipt_id,receipt_json,created_at) VALUES('create-command','digest','goal','create-receipt','{"goal_id":"goal","revision":1,"state":"active","action":"create"}',?)`, []any{stamp}},
		{`INSERT INTO goal_revisions(goal_id,revision,command_id,spec_json,state,created_at) VALUES('goal',1,'create-command','{"objective":"test"}','active',?)`, []any{stamp}},
		{`INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at) VALUES('primary-active','goal',1,'principal','agent','main','primary','','','{}',?)`, []any{stamp}},
		{`INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at) VALUES('primary-uncertain','goal',1,'principal','agent','main','primary','','','{}',?)`, []any{stamp}},
		{`INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at) VALUES('primary-finished','goal',1,'principal','agent','main','primary','','','{}',?)`, []any{stamp}},
		{`INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at) VALUES('delegated-child','goal',1,'principal','child','child-chat','delegated','primary-active','child-origin','{}',?)`, []any{stamp}},
		{`INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at) VALUES('unrelated-primary','other-goal',1,'principal','agent','other-chat','primary','','','{}',?)`, []any{stamp}},
		{`INSERT INTO goal_child_origins(work_origin_id,goal_id,goal_revision,parent_operation_id,state,linked_at) VALUES('child-origin','goal',1,'primary-active','outstanding',?)`, []any{stamp}},
	}
	for _, item := range statements {
		if _, err = tx.Exec(ctx, item.query, item.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
