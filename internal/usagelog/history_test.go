package usagelog

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHistoryBucketsDaysAcrossMonths(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := New(files, nil)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	n := func(v int64) *int64 { return &v }
	add := func(at time.Time, in, out int64, cost *Cost) {
		line := Line{Kind: KindRequest, At: at, Request: &Request{Conversation: "c", UsageCounters: seam.UsageCounters{InputTokens: n(in), OutputTokens: n(out)}, Cost: cost}}
		if _, err := log.Append(line); err != nil {
			t.Fatal(err)
		}
	}
	add(now, 10, 5, &Cost{Amount: "0.25", Currency: "USD"})
	add(now.AddDate(0, 0, -5), 100, 50, &Cost{Amount: "1.5", Currency: "USD"})
	add(now.AddDate(0, 0, -5), 1, 1, nil)
	add(now.AddDate(0, 0, -40), 7, 7, nil) // outside 30 days, inside 90
	got, err := log.History(now, 30, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Points) != 30 || got.Requests != 3 || got.Unpriced != 1 {
		t.Fatalf("points=%d requests=%d unpriced=%d", len(got.Points), got.Requests, got.Unpriced)
	}
	last := got.Points[29]
	if last.Date != "2026-11-02" || last.InputTokens != 10 || last.Cost["USD"] != "0.250000" {
		t.Fatalf("last day = %+v", last)
	}
	if long, err := log.History(now, 90, time.UTC); err != nil || long.Requests != 4 {
		t.Fatalf("90 day = %+v err=%v", long.Requests, err)
	}
	if _, err := log.History(now, 45, time.UTC); err == nil {
		t.Fatal("45 days must be refused")
	}
}
