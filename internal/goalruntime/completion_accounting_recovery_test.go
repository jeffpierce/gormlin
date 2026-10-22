package goalruntime

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type completionUsageReader map[seam.OpaqueID]seam.UsageAttemptView

func (r completionUsageReader) AttemptsByID(_ context.Context, ids []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	rows := make([]seam.UsageAttemptView, 0, len(ids))
	for _, id := range ids {
		if row, ok := r[id]; ok {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

type completionOperationStates map[seam.OpaqueID]seam.GoalOperationState

func (s completionOperationStates) ReadGoalOperationState(_ context.Context, _, operation seam.OpaqueID) (seam.GoalOperationState, error) {
	return s[operation], nil
}

func TestCompletionAccountingRecoveryJoinsPrimaryAndDelegatedTerminalEvidence(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "goal-accounting-recovery.db")
	db, err := ledger.Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	seedCompletionAccountingFixture(t, ctx, db)
	store := goals.NewStore(db, nil, nil)
	runtime := New(store, nil)
	usage := completionUsageFixture()
	states := completionOperationStates{
		"primary-operation":   {Known: true, Terminal: true, State: "completed", TerminalAt: timePtr(time.Now().UTC())},
		"delegated-operation": {Known: true, State: "accepted"},
	}
	runtime.SetUsageReader(usage)
	runtime.SetGoalOperationStateReader(states)
	initial, err := runtime.RecordCompletionAccounting(ctx, "principal", "goal", "complete-receipt", false)
	if err != nil {
		t.Fatal(err)
	}
	if initial.State != "provisional" {
		t.Fatalf("completion without settlement evidence is %q, want provisional", initial.State)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate restart after the completion snapshot was written but before the
	// delegated operation acquired durable terminal state.
	db, err = ledger.Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	runtime = New(goals.NewStore(db, nil, nil), nil)
	runtime.SetUsageReader(usage)
	states["delegated-operation"] = seam.GoalOperationState{Known: true, Terminal: true, State: "completed", TerminalAt: timePtr(time.Now().UTC())}
	runtime.SetGoalOperationStateReader(states)
	if _, err = runtime.ReconcileCompletionAccountingPage(ctx, "", 10); err != nil {
		t.Fatal(err)
	}
	page, err := runtime.ReadGoal(ctx, seam.GoalReadQuery{GoalID: "goal", PrincipalID: "principal", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Goals) != 1 || len(page.Goals[0].CompletionAccounting) < 2 {
		t.Fatalf("recovery did not append a completion accounting snapshot: %+v", page.Goals)
	}
	settled := page.Goals[0].CompletionAccounting[len(page.Goals[0].CompletionAccounting)-1]
	if settled.State != "settled" || settled.Accounting.Coverage != "complete" {
		t.Fatalf("recovery did not settle complete accounting: state=%q coverage=%q reason=%q", settled.State, settled.Accounting.Coverage, settled.Reason)
	}
	if len(settled.Accounting.Attempts) != 2 {
		t.Fatalf("settled accounting has %d attempts, want primary and delegated", len(settled.Accounting.Attempts))
	}
	for _, attempt := range settled.Accounting.Attempts {
		if attempt.OperationID != "primary-operation" && attempt.OperationID != "delegated-operation" {
			t.Fatalf("accounting contains unrelated operation %q", attempt.OperationID)
		}
	}
	lastID := settled.SnapshotID
	if _, err = runtime.ReconcileCompletionAccountingPage(ctx, "", 10); err != nil {
		t.Fatal(err)
	}
	page, err = runtime.ReadGoal(ctx, seam.GoalReadQuery{GoalID: "goal", PrincipalID: "principal", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := page.Goals[0].CompletionAccounting[len(page.Goals[0].CompletionAccounting)-1].SnapshotID; got != lastID {
		t.Fatalf("repeated recovery appended duplicate evidence snapshot %q after %q", got, lastID)
	}
}

func completionUsageFixture() completionUsageReader {
	finished := time.Now().UTC()
	one, two := int64(11), int64(17)
	return completionUsageReader{
		"primary-attempt":   {Attribution: seam.UsageAttribution{AttemptID: "primary-attempt", OperationID: "primary-operation"}, FinishedAt: &finished, Outcome: "completed", Coverage: "complete", Counters: seam.UsageCounters{InputTokens: &one, TotalTokens: &one}},
		"delegated-attempt": {Attribution: seam.UsageAttribution{AttemptID: "delegated-attempt", OperationID: "delegated-operation"}, FinishedAt: &finished, Outcome: "completed", Coverage: "complete", Counters: seam.UsageCounters{InputTokens: &two, TotalTokens: &two}},
	}
}

func seedCompletionAccountingFixture(t *testing.T, ctx context.Context, db *ledger.Ledger) {
	t.Helper()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, migration := range []ledger.Migration{goals.Migration(), goals.AccountingMigration()} {
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(ctx, statement); err != nil {
				t.Fatalf("apply %s: %v", migration.Name, err)
			}
		}
	}
	created := time.Now().UTC()
	stamp := created.Format(time.RFC3339Nano)
	target, err := json.Marshal(seam.GoalTarget{PrincipalID: "principal", StandingAgentID: "agent", Original: seam.ConversationCoordinate{ConversationID: "chat", StandingAgentID: "agent", HeadID: "head", Generation: 1}, Current: seam.ConversationCoordinate{ConversationID: "chat", StandingAgentID: "agent", HeadID: "head", Generation: 1}})
	if err != nil {
		t.Fatal(err)
	}
	receipt := seam.GoalReceipt{ReceiptID: "complete-receipt", CommandID: "complete-command", GoalID: "goal", Revision: 1, State: seam.GoalCompleted, Action: seam.GoalComplete,
		Actor: seam.GoalActorPrimaryAgent, SourceOperation: "primary-operation", CreatedAt: created,
		OperationRefs: []seam.GoalOperationReference{{OperationID: "primary-operation", Role: "primary"}, {OperationID: "delegated-operation", Role: "delegated"}},
		Completion:    &seam.GoalCompletion{Summary: "fixture complete"}}
	receiptJSON, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO goals(goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,revision,created_at,updated_at) VALUES('goal','principal','agent',?,'{"objective":"fixture"}','completed',1,?,?)`, []any{string(target), stamp, stamp}},
		{`INSERT INTO goal_commands(command_id,digest,goal_id,receipt_id,receipt_json,created_at) VALUES('complete-command','digest','goal','complete-receipt',?,?)`, []any{string(receiptJSON), stamp}},
		{`INSERT INTO goal_revisions(goal_id,revision,command_id,spec_json,state,created_at) VALUES('goal',1,'complete-command','{"objective":"fixture"}','completed',?)`, []any{stamp}},
		{`INSERT INTO goal_usage_memberships(attempt_id,goal_id,goal_revision,work_role,linked_at) VALUES('primary-attempt','goal',1,'primary',?)`, []any{stamp}},
		{`INSERT INTO goal_usage_memberships(attempt_id,goal_id,goal_revision,work_role,linked_at) VALUES('delegated-attempt','goal',1,'delegated',?)`, []any{stamp}},
		{`INSERT INTO goal_child_origins(work_origin_id,goal_id,goal_revision,parent_operation_id,state,linked_at) VALUES('child-origin','goal',1,'primary-operation','completed',?)`, []any{stamp}},
	} {
		if _, err = tx.Exec(ctx, row.query, row.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func timePtr(value time.Time) *time.Time { return &value }
