package goalruntime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type acceptedWorkFixture struct{ history seam.GoalAcceptedWorkHistory }

func (f acceptedWorkFixture) ReadGoalAcceptedWork(context.Context, seam.GoalAcceptedWorkQuery) (seam.GoalAcceptedWorkHistory, error) {
	return f.history, nil
}

func (acceptedWorkFixture) ReadGoalOperationState(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.GoalOperationState, error) {
	return seam.GoalOperationState{}, nil
}

func TestTokenBudgetUsesAttributedTotalsAndKeepsPartialCoverage(t *testing.T) {
	at := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	budget := seam.GoalBudget{BudgetID: "tokens", Kind: seam.GoalBudgetTokens, Unit: "tokens", Limit: "100"}
	one, two := int64(8), int64(4)
	complete := tokenBudgetObservation(budget, []seam.OpaqueID{"a", "b"}, nil, []seam.UsageAttemptView{
		{Attribution: seam.UsageAttribution{AttemptID: "a"}, Coverage: "complete", Counters: seam.UsageCounters{TotalTokens: &one}},
		{Attribution: seam.UsageAttribution{AttemptID: "b"}, Coverage: "complete", Counters: seam.UsageCounters{TotalTokens: &two}},
	}, nil, at)
	if complete.State != "within_limit" || complete.Coverage != "complete" || complete.ObservedValue == nil || *complete.ObservedValue != "12" {
		t.Fatalf("complete usage = %+v", complete)
	}

	input, output := int64(10), int64(5)
	partial := tokenBudgetObservation(budget, []seam.OpaqueID{"a", "missing"}, nil, []seam.UsageAttemptView{
		{Attribution: seam.UsageAttribution{AttemptID: "a"}, Coverage: "partial", Counters: seam.UsageCounters{InputTokens: &input, OutputTokens: &output}},
	}, nil, at)
	if partial.State != "unknown" || partial.Coverage != "partial" || partial.ObservedValue == nil || *partial.ObservedValue != "15" {
		t.Fatalf("partial usage = %+v", partial)
	}
}

func TestTokenBudgetDoesNotTreatUnallocatedOrMissingUsageAsZero(t *testing.T) {
	at := time.Now().UTC()
	budget := seam.GoalBudget{BudgetID: "tokens", Kind: seam.GoalBudgetTokens, Unit: "tokens", Limit: "100"}
	missing := tokenBudgetObservation(budget, []seam.OpaqueID{"missing"}, nil, nil, nil, at)
	if missing.State != "unknown" || missing.Coverage != "unknown" || missing.ObservedValue != nil {
		t.Fatalf("missing usage = %+v", missing)
	}
	value := int64(8)
	unallocated := tokenBudgetObservation(budget, []seam.OpaqueID{"a"}, []seam.OpaqueID{"b"}, []seam.UsageAttemptView{
		{Attribution: seam.UsageAttribution{AttemptID: "a"}, Coverage: "complete", Counters: seam.UsageCounters{TotalTokens: &value}},
	}, nil, at)
	if unallocated.State != "unknown" || unallocated.Coverage != "partial" || unallocated.ObservedValue == nil {
		t.Fatalf("unallocated usage = %+v", unallocated)
	}
}

func TestEmptyTokenBudgetNeedsBothCompleteAuthorities(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "empty-budget.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range []ledger.Migration{goals.Migration(), goals.AttributionRepairMigration(), goals.AccountingMigration()} {
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	created := time.Now().UTC().Add(-time.Minute)
	stamp := created.Format(time.RFC3339Nano)
	if _, err = tx.Exec(ctx, `INSERT INTO goals(goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,revision,created_at,updated_at) VALUES('g','p','a','{}','{}','active',1,?,?)`, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	goalStore := goals.NewStore(db, nil, nil)
	view := seam.GoalView{GoalID: "g", Target: seam.GoalTarget{PrincipalID: "p", StandingAgentID: "a"}}
	budget := seam.GoalBudget{BudgetID: "tokens", Kind: seam.GoalBudgetTokens, Unit: "tokens", Limit: "1"}
	complete := seam.GoalAcceptedWorkHistory{Complete: true, ObservedAt: time.Now().UTC(), Reason: "retained exact history"}
	runtime := &Runtime{store: goalStore, operationStateReader: acceptedWorkFixture{complete}}
	got := emptyTokenBudgetObservation(ctx, runtime, budget, view, time.Now().UTC())
	if got.State != "within_limit" || got.Coverage != "complete" || got.ObservedValue == nil || *got.ObservedValue != "0" {
		t.Fatalf("fully proved empty work should be measured zero: %+v", got)
	}
	accepted := complete
	accepted.AcceptedOperationCount = 1
	runtime.operationStateReader = acceptedWorkFixture{accepted}
	got = emptyTokenBudgetObservation(ctx, runtime, budget, view, time.Now().UTC())
	if got.State != "unknown" || got.Coverage != "unknown" || got.ObservedValue != nil {
		t.Fatalf("accepted work without token evidence must stay unknown: %+v", got)
	}
	incomplete := complete
	incomplete.Complete = false
	runtime.operationStateReader = acceptedWorkFixture{incomplete}
	got = emptyTokenBudgetObservation(ctx, runtime, budget, view, time.Now().UTC())
	if got.State != "unknown" || got.ObservedValue != nil {
		t.Fatalf("incomplete conversation history must stay unknown: %+v", got)
	}
}
