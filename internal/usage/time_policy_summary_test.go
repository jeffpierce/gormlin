package usage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestTimePolicySummaryClipsAndUnionsExactRouteModelLane(t *testing.T) {
	ctx := context.Background()
	db, err := homes.Open(filepath.Dir(filepath.Join(t.TempDir(), "time-policy.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil)

	account, route, lane := seam.OpaqueID("account-time-policy"), seam.OpaqueID("route-time-policy"), seam.OpaqueID("payer-time-policy")
	base := time.Now().UTC().Truncate(time.Second).Add(-3 * time.Minute)
	qwen := seam.RequestLimitScope{AccountID: string(account), RouteInstanceID: string(route), VendorModelID: "qwen3:4b", ExecutionMode: seam.ExecutionMode("ordinary"), BillingLaneID: string(lane), IntendedClass: "local"}
	windowStart, windowEnd := base.Add(20*time.Second), base.Add(80*time.Second)

	addDispatched := func(id, model string, dispatched, finished time.Time) {
		t.Helper()
		binding := seam.BindingCoordinate{AccountID: account, RouteInstanceID: route, VendorModelID: model, ExecutionMode: seam.ExecutionMode("ordinary")}
		attr := seam.UsageAttribution{
			AttemptID: seam.OpaqueID(id), OperationID: seam.OpaqueID(id + "-operation"), ConversationID: "time-policy-conversation",
			SelectedBinding: binding, AdmittedAt: dispatched.Add(-time.Second),
			SelectedRouteModel: &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
				AccountID: account, RouteInstanceID: route, VendorModelID: model, ExecutionMode: seam.ExecutionMode("ordinary"), BillingLaneID: lane,
			}},
			Metadata: seam.UsageBindingMetadata{VendorID: "local", BillingLaneID: string(lane), IntendedClass: "local"},
		}
		if err := store.BeginAttempt(ctx, attr); err != nil {
			t.Fatalf("begin %s: %v", id, err)
		}
		// Possible effect is reserved before the exact provider dispatch boundary.
		if err := store.MarkEffect(ctx, attr.AttemptID, seam.UsageEffect{ObservedAt: dispatched.Add(-time.Millisecond)}); err != nil {
			t.Fatalf("mark effect %s: %v", id, err)
		}
		if err := store.MarkDispatched(ctx, attr.AttemptID, dispatched); err != nil {
			t.Fatalf("mark dispatched %s: %v", id, err)
		}
		if err := store.FinishAttempt(ctx, attr.AttemptID, seam.UsageAttemptResult{Outcome: "completed", FinishedAt: finished}); err != nil {
			t.Fatalf("finish %s: %v", id, err)
		}
	}

	// The first run crosses the window start. The second overlaps it; the
	// qwen union is [start,start+40s], not the sum of both intervals.
	addDispatched("time-policy-qwen-a", "qwen3:4b", base.Add(10*time.Second), base.Add(40*time.Second))
	addDispatched("time-policy-qwen-b", "qwen3:4b", base.Add(30*time.Second), base.Add(60*time.Second))
	// This other model would extend the result by another 20 seconds if the
	// meter merged attempts without first enforcing the exact route/model lane.
	addDispatched("time-policy-other-model", "llama3:8b", base.Add(60*time.Second), base.Add(80*time.Second))

	summary, err := store.TimePolicySummary(ctx, seam.TimePolicyQuery{Scope: qwen, WindowStart: windowStart, WindowEnd: windowEnd})
	if err != nil {
		t.Fatal(err)
	}
	if summary.ElapsedMilliseconds != 40_000 || !summary.Complete || len(summary.Gaps) != 0 {
		t.Fatalf("exact-lane clipped union = elapsed %dms, complete=%v, gaps=%+v; want 40000ms and complete", summary.ElapsedMilliseconds, summary.Complete, summary.Gaps)
	}
	if summary.ScannedAttempts != 2 || summary.QualifiedIntervals != 1 {
		t.Fatalf("exact-lane interval inventory = scanned %d, merged intervals %d; want 2 and 1", summary.ScannedAttempts, summary.QualifiedIntervals)
	}
}
