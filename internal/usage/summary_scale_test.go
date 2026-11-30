package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// scaleStore is estimateStore for benchmarks: one empty store on a temp data root.
func scaleStore(tb testing.TB) *Store {
	tb.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(tb.TempDir(), log)
	if err != nil {
		tb.Fatal(err)
	}
	return NewStore(h, log)
}

// scaleAttempt is one finished provider request as a summary read must traverse
// it: decisions, observations, counters and raw facts, not a bare id.
func scaleAttempt(i int, admitted time.Time, subscription bool) attemptState {
	id := seam.OpaqueID(fmt.Sprintf("attempt-%06d", i))
	finished := admitted.Add(2 * time.Second)
	observed := admitted.Add(3 * time.Second)
	binding := seam.BindingCoordinate{ModelBindingID: "binding-a", AccountID: "account-a", RouteInstanceID: "route-a",
		RouteTypeID: "route-type-a", RouteGeneration: 3, VendorModelID: "gpt-6-luna", ExecutionMode: "stream"}
	class, lane := "metered-api", "metered-api"
	if subscription {
		binding.AccountID, class, lane = "account-sub", "subscription", "subscription"
	}
	count := func(v int64) *int64 { return &v }
	counters := seam.UsageCounters{InputTokens: count(1000), OutputTokens: count(200), CacheReadTokens: count(300),
		CacheWriteTokens: count(20), CacheWrite5mTokens: count(10), CacheWrite1hTokens: count(10),
		ReasoningTokens: count(50), TotalTokens: count(1200)}
	rule := &seam.RequestLimitRule{PolicyID: "policy-a", Scope: seam.RequestLimitScope{RouteInstanceID: "route-a"}, Enabled: true, RequestLimit: 500}
	amount := "0.000123"
	return attemptState{view: seam.UsageAttemptView{
		Attribution: seam.UsageAttribution{
			AttemptID: id, OperationID: seam.OpaqueID("op-" + string(id)), TraceID: seam.OpaqueID("trace-" + string(id)),
			ConversationID: "conversation-a", StandingAgentID: "sandy", Generation: i, DispatchOrdinal: 2,
			RequestedBinding: binding, SelectedBinding: binding,
			SelectedRouteModel: &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{VendorModelID: "gpt-6-luna"},
				ObservationAt: admitted},
			Metadata:       seam.UsageBindingMetadata{VendorID: "openai", AccountLabel: "Account A", BillingLaneID: lane, IntendedClass: class, ConfiguredAuthSource: "oauth"},
			AdmittedAt:     admitted,
			ConfigRevision: seam.ConfigRevisionString("42"),
		},
		EffectAt:           &admitted,
		DispatchedAt:       &admitted,
		FinishedAt:         &finished,
		Outcome:            "completed",
		Coverage:           "complete",
		Counters:           counters,
		EvidenceCount:      3,
		FirstEvidenceID:    "evidence-a",
		LatestEvidenceID:   "evidence-c",
		LastSource:         "anthropic.messages",
		LastObservedAt:     &observed,
		UsageEvidenceClass: "provider_reported",
		ReceiptID:          "receipt-a",
		ProviderRequestID:  "request-a",
		ProviderSession:    &seam.ProviderSession{ProviderSessionID: "session-a", ProviderTurnID: "turn-a"},
		LastObservation: &seam.UsageObservation{Source: "anthropic.messages", SourceKey: "usage", Scope: "request_cumulative",
			Counters: counters, Last: &counters, RawFacts: json.RawMessage(`{"input_tokens":1000,"output_tokens":200}`),
			ProviderRequestID: "request-a", ObservedAt: observed, EvidenceClass: "provider_reported", Complete: true,
			Allowance: &seam.Allowance{FiveHour: &seam.AllowanceWindow{Utilization: 0.42, Status: "allowed"}}},
		PolicyDecision:      &seam.RequestPolicyDecision{DecisionID: "decision-a", AttemptID: id, Outcome: "allowed", OccupiedBefore: int64(i % 500), Rule: rule, CreatedAt: admitted},
		TimePolicyDecision:  &seam.TimePolicyDecision{DecisionID: "time-a", AttemptID: id, Outcome: "allowed", CreatedAt: admitted},
		MoneyPolicyDecision: &seam.MoneyPolicyDecision{DecisionID: "money-a", AttemptID: id, Outcome: "allowed", CreatedAt: admitted},
		PolicyAuthorization: &seam.PolicyAdmissionAuthorization{Action: "accept", SendOnce: true},
		RecordedCost:        &seam.UsageRecordedCost{Amount: amount, Currency: "USD", Coverage: "complete", At: finished},
	}}
}

// scaleWindowStore is one high-volume day: every attempt falls in the queried
// window, so the read both totals them and hands them to window valuation.
func scaleWindowStore(tb testing.TB, count int) (*Store, seam.UsageSummaryRequest) {
	tb.Helper()
	dayStart := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	dayEnd := dayStart.AddDate(0, 0, 1)
	store := scaleStore(tb)
	for i := 0; i < count; i++ {
		store.attempts.put(scaleAttempt(i, dayStart.Add(time.Duration(i)*time.Second), i%500 == 0))
	}
	return store, seam.UsageSummaryRequest{WindowStart: &dayStart, WindowEnd: &dayEnd, Limit: 25}
}

// scaleHistoryStore is the shape the 15:44 idle profile showed: a long-lived
// book whose attempts are nearly all subscription traffic, queried for one day's
// window. accountAllowances reads the whole book for a reading, so this is where
// the per-request deep clone of the history dominated.
func scaleHistoryStore(tb testing.TB, count int) (*Store, seam.UsageSummaryRequest) {
	tb.Helper()
	first := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	windowStart := first.AddDate(0, 0, 29)
	windowEnd := windowStart.AddDate(0, 0, 1)
	store := scaleStore(tb)
	for i := 0; i < count; i++ {
		store.attempts.put(scaleAttempt(i, first.Add(time.Duration(i)*43*time.Second), true))
	}
	return store, seam.UsageSummaryRequest{WindowStart: &windowStart, WindowEnd: &windowEnd, Limit: 25}
}

func benchmarkCaptureSummary(b *testing.B, store *Store, query seam.UsageSummaryRequest) {
	b.Helper()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		capture, err := store.CaptureSummary(context.Background(), query)
		if err != nil {
			b.Fatal(err)
		}
		if capture.Summary.Totals.Attempts == 0 || len(capture.Attempts) != capture.Summary.Totals.Attempts {
			b.Fatalf("capture saw %d totals but %d attempts", capture.Summary.Totals.Attempts, len(capture.Attempts))
		}
	}
}

// BenchmarkCaptureSummary60k is the per-request cost of the ambient Today read
// over ~60k attempts. It must scale with the page and the answer, not with a
// deep copy of the whole book.
func BenchmarkCaptureSummary60k(b *testing.B) {
	b.Run("window-60k", func(b *testing.B) {
		store, query := scaleWindowStore(b, 60000)
		benchmarkCaptureSummary(b, store, query)
	})
	b.Run("history-60k-day", func(b *testing.B) {
		store, query := scaleHistoryStore(b, 60000)
		benchmarkCaptureSummary(b, store, query)
	})
}

// TestCaptureSummaryOutlivesLaterObservation pins the sharing contract: a
// capture already returned keeps its readings when a later observation replaces
// the store's state, and the page it hands out cannot write back into the store.
func TestCaptureSummaryOutlivesLaterObservation(t *testing.T) {
	dayStart := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	dayEnd := dayStart.AddDate(0, 0, 1)
	store := scaleStore(t)
	for i := 0; i < 3; i++ {
		store.attempts.put(scaleAttempt(i, dayStart.Add(time.Duration(i)*time.Minute), false))
	}
	query := seam.UsageSummaryRequest{WindowStart: &dayStart, WindowEnd: &dayEnd, Limit: 2}
	first, err := store.CaptureSummary(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	if first.Summary.Totals.Attempts != 3 || len(first.Summary.Attempts) != 2 {
		t.Fatalf("first capture: %d totals, %d page rows", first.Summary.Totals.Attempts, len(first.Summary.Attempts))
	}
	replacement := scaleAttempt(2, dayStart.Add(2*time.Minute), false)
	replacement.view.Counters.InputTokens = func() *int64 { v := int64(7); return &v }()
	store.attempts.put(replacement)
	if got := *first.Summary.Attempts[0].Counters.InputTokens; got != 1000 {
		t.Fatalf("a later observation changed an earlier capture: input tokens %d, want 1000", got)
	}
	*first.Summary.Attempts[0].Counters.InputTokens = 999
	again, err := store.CaptureSummary(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	readings := map[seam.OpaqueID]int64{}
	for _, row := range again.Summary.Attempts {
		readings[row.Attribution.AttemptID] = *row.Counters.InputTokens
	}
	if len(readings) != 2 {
		t.Fatalf("second capture page rows = %d, want 2", len(readings))
	}
	for id, got := range readings {
		want := int64(1000)
		if id == "attempt-000002" {
			want = 7
		}
		if got != want {
			t.Fatalf("page row for %s: input tokens %d, want %d (page mutation reached the store)", id, got, want)
		}
	}
}
