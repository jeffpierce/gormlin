package message

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// Exercise the encoder -> effect -> month line -> Auto reader path. Even a
// legacy attempt was estimated; that must not create a delivery receipt.
func persistedGuideRow(t *testing.T, log *slog.Logger, row seam.UsageAttemptView, req seam.DispatchRequest, record bool) seam.UsageAttemptView {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), log)
	check(err)
	store := usage.NewStore(h, log)
	a := row.Attribution
	check(store.BeginAttempt(ctx, a))
	observer := &dispatchUsageObserver{store: store, id: a.AttemptID}
	req.UsageObserver = observer
	contextplan.Estimate(req)
	if record {
		provider.WireStandingInstructions(req)
	}
	check(observer.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: a.AdmittedAt}))
	check(observer.DispatchStarted(ctx, a.AdmittedAt))
	check(observer.Observe(ctx, seam.UsageObservation{Source: "provider", Scope: "request_cumulative", Complete: true,
		Counters: row.Counters, ContextWindow: row.LastObservation.ContextWindow, ObservedAt: a.AdmittedAt}))
	check(store.FinishAttempt(ctx, a.AttemptID, seam.UsageAttemptResult{Outcome: string(seam.OutcomeCompleted), FinishedAt: a.AdmittedAt}))
	rows, err := usage.NewStore(h, log).RecentConversationAttempts(ctx, a.ConversationID, 200)
	check(err)
	if len(rows) != 1 || (rows[0].GuideTokens != nil) != record {
		t.Fatalf("expected one reloaded attempt with guide evidence=%v, got %+v", record, rows)
	}
	return rows[0]
}
