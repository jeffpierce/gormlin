package goalruntime

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type countedGoalUsageRead struct{ calls int }

func (r *countedGoalUsageRead) AttemptsByID(context.Context, []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	r.calls++
	return nil, nil
}

func TestCurrentGoalReadDoesNotComputeRuntimeAccounting(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "current.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	applyGoalSchema(t, ctx, db)
	seedStopGoal(t, ctx, db)
	runtime := New(goals.NewStore(db, nil, nil), nil)
	usage := &countedGoalUsageRead{}
	runtime.SetUsageReader(usage)
	query := seam.GoalReadQuery{GoalID: "goal", PrincipalID: "principal", Projection: seam.GoalReadCurrent}
	page, err := runtime.ReadGoal(ctx, query)
	if err != nil || usage.calls != 0 || page.Goals[0].Accounting != nil || !page.Goals[0].HistoryOmitted {
		t.Fatal("current runtime read computed or claimed accounting")
	}
	query.Projection, query.History = seam.GoalReadDetail, &seam.GoalHistoryReadQuery{Section: seam.GoalHistoryReceipts}
	query.GoalID, query.StandingAgentID = "", "agent"
	page, err = runtime.ReadGoal(ctx, query)
	if err != nil || usage.calls != 0 || page.History == nil || page.History.Mode != seam.GoalHistoryCatalogMode || len(page.Goals) != 0 {
		t.Fatal("detail selection catalog computed accounting or duplicated outer goal payload")
	}
	query.History, query.GoalID = nil, "goal"
	query.Projection = ""
	page, err = runtime.ReadGoal(ctx, query)
	if err != nil || usage.calls != 1 || page.Goals[0].Accounting == nil || page.Goals[0].HistoryOmitted {
		t.Fatal("legacy runtime accounting behavior was not preserved")
	}
}
