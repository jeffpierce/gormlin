package usage

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func estimateStore(t *testing.T) *Store {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(h, log)
}

func beginAttempt(t *testing.T, s *Store, id string) seam.OpaqueID {
	t.Helper()
	attempt := seam.OpaqueID(id)
	err := s.BeginAttempt(context.Background(), seam.UsageAttribution{AttemptID: attempt, OperationID: "op-" + attempt,
		SelectedBinding: seam.BindingCoordinate{AccountID: "acct", VendorModelID: "gpt-6-luna"},
		Metadata:        seam.UsageBindingMetadata{VendorID: "openai", BillingLaneID: "api", IntendedClass: "metered-api"},
		AdmittedAt:      time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	return attempt
}

// A cancelled request that reached the provider reports no usage; the host's
// estimate prices it, marked estimated, with its reason and bases.
func TestCancelledDispatchedRequestIsEstimatedNotUnavailable(t *testing.T) {
	ctx := context.Background()
	s := estimateStore(t)
	id := beginAttempt(t, s, "att-dispatched")
	if err := s.MarkEffect(ctx, id, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	estimate := &seam.UsageHostEstimate{Reason: seam.UsageEstimateCancelled, InputTokens: 1200, OutputTokens: 40,
		InputBasis: seam.UsageEstimateBasisHostRequest, OutputBasis: seam.UsageEstimateBasisStreamedOutput}
	if err := s.FinishAttempt(ctx, id, seam.UsageAttemptResult{Outcome: "cancelled", HostEstimate: estimate}); err != nil {
		t.Fatal(err)
	}
	views, err := s.AttemptsByID(ctx, []seam.OpaqueID{id})
	if err != nil || len(views) != 1 {
		t.Fatalf("attempt read: %v %d", err, len(views))
	}
	v := views[0]
	if v.Coverage != "estimated" || v.HostEstimate == nil || v.HostEstimate.Reason != seam.UsageEstimateCancelled {
		t.Fatalf("want an estimated row with its reason, got coverage %q estimate %+v", v.Coverage, v.HostEstimate)
	}
	if v.Counters.InputTokens == nil || *v.Counters.InputTokens != 1200 || v.Counters.OutputTokens == nil || *v.Counters.OutputTokens != 40 {
		t.Fatalf("estimated counters not recorded: %+v", v.Counters)
	}
}

// A request that never reached the provider stays costless: no effect, no estimate.
func TestNoEffectRequestIsNotEstimated(t *testing.T) {
	ctx := context.Background()
	s := estimateStore(t)
	id := beginAttempt(t, s, "att-no-effect")
	estimate := &seam.UsageHostEstimate{Reason: seam.UsageEstimateCancelled, InputTokens: 1200}
	if err := s.FinishAttempt(ctx, id, seam.UsageAttemptResult{Outcome: "cancelled", NoEffectQualified: true, HostEstimate: estimate}); err != nil {
		t.Fatal(err)
	}
	views, _ := s.AttemptsByID(ctx, []seam.OpaqueID{id})
	if len(views) != 1 || views[0].HostEstimate != nil || views[0].Reason != "adapter_preflight_no_effect" {
		t.Fatalf("a no-effect request must stay unpriced, got %+v", views)
	}
}
