package alerts

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A schedule's bad run reaches the operator like a blocked goal: host words in
// the app and in a toast, and one on the badge until its owner drops it.
func TestScheduleRunAlertReachesTheOperator(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil)
	source := []seam.AlertEvent{{ID: "schedule-run:s:o", EventKind: seam.AlertScheduleRun, StandingAgentID: "a", Title: `Sandy: "Morning report"`, Reason: "Its agent is turned off."}}
	store.AddDerivedEvents(func(context.Context) []seam.AlertEvent { return source })
	view, err := store.ReadProjection(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const body = `Sandy: "Morning report". Its agent is turned off.`
	if len(view.Events) != 1 || view.Events[0].NoticeTitle != "A scheduled run did not finish" || view.Events[0].NoticeBody != body || view.Badge.WaitingCount != 1 {
		t.Fatalf("events %+v, badge %+v", view.Events, view.Badge)
	}
	if title, text := NewToastDelivery(store, &sentToasts{}, nil).toastText(ctx, source[0]); title != view.Events[0].NoticeTitle || text != body {
		t.Fatalf("toast says %q %q", title, text)
	}
	source = nil
	if view, err = store.ReadProjection(ctx); err != nil || len(view.Events) != 0 || view.Badge.WaitingCount != 0 {
		t.Fatalf("after the owner dropped it: %+v %+v %v", view.Events, view.Badge, err)
	}
}
