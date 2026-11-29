package usage

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSummaryCapturesAllAttemptsOnHighVolumeDay(t *testing.T) {
	const count = 10001
	store := estimateStore(t)
	start := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	input := int64(10)
	for i := range count {
		id := seam.OpaqueID(fmt.Sprintf("attempt-%05d", i))
		store.attempts.put(attemptState{view: seam.UsageAttemptView{
			Attribution: seam.UsageAttribution{
				AttemptID: id, AdmittedAt: start.Add(time.Duration(i) * time.Second),
				SelectedBinding: seam.BindingCoordinate{AccountID: "account"},
			},
			Counters: seam.UsageCounters{InputTokens: &input},
			Coverage: "complete",
		}})
	}

	query := seam.UsageSummaryRequest{WindowStart: &start, WindowEnd: &end, Limit: 1}
	capture, err := store.CaptureSummary(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	summary := capture.Summary
	if summary.Totals.Attempts != count || len(capture.Attempts) != count {
		t.Fatalf("summary attempts = %d, captured for pricing = %d, want %d for both",
			summary.Totals.Attempts, len(capture.Attempts), count)
	}
	if tokens := summary.Totals.Counters.InputTokens; tokens == nil || *tokens != count*input {
		t.Fatalf("want %d input tokens across all attempts, got %v", count*input, tokens)
	}
	if len(summary.Attempts) != 1 || summary.Attempts[0].Attribution.AttemptID != "attempt-10000" || summary.NextCursor == "" {
		t.Fatal("expected only the newest attempt and a cursor for the next detail page")
	}
}
