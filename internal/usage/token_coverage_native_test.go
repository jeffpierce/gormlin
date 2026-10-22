package usage

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The resumed rows are frozen native-accounting fixtures; baseline admission
// qualification is covered by native_continuation_effect_test. Here exercise
// actual late-event retention and the complete bounded summary projection.
func TestLateNativeTokenCoverageUsesCountedRangesWithinScope(t *testing.T) {
	for _, tc := range []struct {
		name, session            string
		base, end                int64
		generation, dayOffset    int
		wantDayGap, wantWholeGap int
	}{
		{"successor_already_counts_late_delta", "thread", 100, 150, 1, 0, 0, 0},
		{"successor_in_next_day", "thread", 100, 150, 1, 1, 1, 0},
		{"different_native_thread", "other-thread", 100, 150, 1, 0, 1, 1},
		{"successor_only_covers_part", "thread", 100, 105, 1, 0, 1, 1},
		{"successor_baseline_excludes_late_delta", "thread", 110, 150, 1, 0, 1, 1},
		{"new_generation_bucket_same_thread", "thread", 100, 150, 2, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "late.db"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if _, _, err = l.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			s := NewStore(l, nil)
			at := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
			seedFrozenNativeCounters(t, l, "old", "thread", 1, at, 0, 0, 100, 20)
			observation := seam.UsageObservation{Source: "codex.app-server.thread/tokenUsage/updated", Scope: "thread_cumulative", Complete: true,
				ProviderSession: &seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "old-turn"},
				ObservedAt:      at.Add(time.Minute), Counters: testNativeCounters(100, 20), Reason: "usage_update"}
			if err = s.ObserveLate(ctx, "old", observation); err != nil {
				t.Fatal(err)
			}
			dayStart, dayEnd := at.Add(-12*time.Hour), at.Add(12*time.Hour)
			query := seam.UsageSummaryRequest{WindowStart: &dayStart, WindowEnd: &dayEnd}
			unchanged, err := s.Summary(ctx, query)
			if err != nil || unchanged.Totals.TokenCoverage.InputGapAttempts != 0 || unchanged.Totals.TokenCoverage.OutputGapAttempts != 0 {
				t.Fatalf("unchanged late evidence created a token gap: %+v %v", unchanged.Totals, err)
			}
			observation.Counters, observation.ObservedAt = testNativeCounters(110, 20), at.Add(2*time.Minute)
			if err = s.ObserveLate(ctx, "old", observation); err != nil {
				t.Fatal(err)
			}
			beforeNext, err := s.Summary(ctx, query)
			if err != nil || beforeNext.Totals.TokenCoverage.InputGapAttempts != 1 || beforeNext.Totals.TokenCoverage.OutputGapAttempts != 0 || *beforeNext.Totals.Counters.InputTokens != 100 {
				t.Fatalf("late input-only delta changed frozen accounting or missed its gap: %+v %v", beforeNext.Totals, err)
			}
			seedFrozenNativeCounters(t, l, "next", tc.session, tc.generation, at.Add(time.Duration(tc.dayOffset)*24*time.Hour+time.Hour), tc.base, 20, tc.end, 30)
			day, err := s.Summary(ctx, query)
			if err != nil || day.Totals.TokenCoverage.InputGapAttempts != tc.wantDayGap || day.Totals.TokenCoverage.OutputGapAttempts != 0 {
				t.Fatalf("scoped day coverage: %+v %v", day.Totals, err)
			}
			wholeEnd := dayEnd.Add(48 * time.Hour)
			query.WindowEnd = &wholeEnd
			whole, err := s.Summary(ctx, query)
			if err != nil || whole.Totals.TokenCoverage.InputGapAttempts != tc.wantWholeGap || whole.Totals.TokenCoverage.OutputGapAttempts != 0 {
				t.Fatalf("whole chain coverage: %+v %v", whole.Totals, err)
			}
			if *whole.Totals.Counters.InputTokens != 100+tc.end-tc.base || *whole.Totals.Counters.OutputTokens != 30 {
				t.Fatalf("late evidence was charged twice or rewritten: %+v", whole.Totals.Counters)
			}
			for _, groups := range [][]seam.UsageGroup{whole.Providers, whole.Agents, whole.Sessions, whole.Lanes} {
				if len(groups) != 1 || groups[0].Totals.TokenCoverage.InputGapAttempts != tc.wantWholeGap {
					t.Fatalf("group scope differs: %+v", groups)
				}
			}
			if tc.generation == 2 {
				for _, bucket := range whole.Buckets {
					want := 0
					if bucket.RouteGeneration == 1 {
						want = 1
					}
					if bucket.Totals.TokenCoverage.InputGapAttempts != want {
						t.Fatalf("bucket inherited another bucket's range coverage: %+v", bucket)
					}
				}
			}
		})
	}
}

func seedFrozenNativeCounters(t *testing.T, l *ledger.Ledger, id, session string, generation int, at time.Time, baseInput, baseOutput, input, output int64) {
	t.Helper()
	baseline, end := testNativeCounters(baseInput, baseOutput), testNativeCounters(input, output)
	snapshot, _ := subtract(end, baseline)
	finished := at.Add(time.Second)
	view := seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: seam.OpaqueID(id), OperationID: seam.OpaqueID(id + "-operation"),
		ConversationID: "conversation", StandingAgentID: "agent", AdmittedAt: at, CredentialSource: "credential-source",
		SelectedBinding: seam.BindingCoordinate{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "codex", RouteGeneration: generation, VendorModelID: "model", ExecutionMode: seam.ExecutionModeNativeAgent},
		Metadata:        seam.UsageBindingMetadata{VendorID: "openai", BillingLaneID: "lane", IntendedClass: "subscription"}},
		EffectAt: &at, DispatchedAt: &at, FinishedAt: &finished, Outcome: "completed", Coverage: "complete", Counters: snapshot,
		ProviderSession: &seam.ProviderSession{ProviderSessionID: session, ProviderTurnID: id + "-turn"}}
	view.LastObservation = &seam.UsageObservation{Source: "codex.app-server.thread/tokenUsage/updated", Scope: "thread_cumulative", Complete: true,
		ProviderSession: view.ProviderSession, ObservedAt: finished, Counters: end}
	tx, err := l.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = insertAttempt(context.Background(), tx, view, ""); err != nil {
		t.Fatal(err)
	}
	beforeJSON, _ := json.Marshal(baseline)
	endJSON, _ := json.Marshal(end)
	if _, err = tx.Exec(context.Background(), `UPDATE usage_attempts SET baseline_json=?,cumulative_json=? WHERE attempt_id=?`, string(beforeJSON), string(endJSON), id); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func testNativeCounters(input, output int64) seam.UsageCounters {
	total := input + output
	return seam.UsageCounters{InputTokens: &input, OutputTokens: &output, TotalTokens: &total}
}
