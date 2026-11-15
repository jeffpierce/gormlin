package billing

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Synthetic memory-only authority: no profile, account, provider or filesystem.
func TestGlobalReportRetention(t *testing.T) {
	b := &book{slog: slog.New(slog.NewTextHandler(io.Discard, nil)), byID: map[seam.OpaqueID]seam.BillingReport{}, latest: map[string]seam.OpaqueID{}, attempts: map[string]attemptNote{}}
	history := []seam.BillingReport{}
	b.lookup = func(match func(seam.BillingReport) bool) (seam.BillingReport, bool, error) {
		var out seam.BillingReport
		ok := false
		for _, r := range history {
			if match(r) {
				out, ok = r, true
			}
		}
		return out, ok, nil
	}
	day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var active seam.BillingReport
	for i := 0; i < 1024; i++ {
		r := seam.BillingReport{ID: seam.OpaqueID(fmt.Sprintf("r%d", i)), Source: seam.BillingSourceConfig{ID: "synthetic"}, SourceDigest: fmt.Sprintf("config%d", i%7), WindowStart: day.AddDate(0, 0, i), WindowEnd: day.AddDate(0, 0, i+1), ObservedAt: day, RowCount: 1, Rows: []seam.BillingRow{{Money: seam.BillingMoney{Amount: "1", Currency: "USD"}}}, Totals: []seam.BillingMoney{}, PageSHA256: []string{"same"}}
		history = append(history, r)
		b.retain(r)
		b.note(reportKey(r), attemptNote{at: day, state: "success"})
		if i == 0 {
			active, _ = b.report(r.ID)
		}
		if len(b.byID) > 256 || len(b.latest) > 256 || len(b.order) > 256 || len(b.attempts) > 256 || len(b.attemptOrder) > 256 {
			t.Fatal("global retention exceeded")
		}
	}
	if _, ok := b.byID[active.ID]; ok {
		t.Fatal("oldest body still owned")
	}
	if active.Rows[0].Money.Amount != "1" {
		t.Fatal("eviction changed active value")
	}
	got, ok := b.report(active.ID)
	if !ok || got.ID != active.ID || got.Rows[0].Money.Amount != "1" {
		t.Fatal("exact evicted report lost")
	}
	snap, err := b.snapshot(active.Source.ID, active.SourceDigest, formatTime(active.WindowStart), formatTime(active.WindowEnd))
	if err != nil || snap.Report == nil || snap.Report.ID != active.ID || !snap.Report.RowsOmitted {
		t.Fatal("evicted current view lost", err)
	}
	// Nil append authority ensures an unchanged evicted report is not rewritten.
	same := active
	same.ID = "same-content-new-id"
	if err := b.save(same); err != nil {
		t.Fatal(err)
	}
	if len(b.byID) != 256 || len(b.attempts) != 256 {
		t.Fatal("demand read or dedup escaped bound")
	}
	newer := active
	newer.ID = "newer"
	newer.PageSHA256 = []string{"changed"}
	history = append(history, newer)
	b.retain(newer)
	_, _ = b.report(active.ID)
	latest, ok, err := b.latestReport(reportKey(active))
	if err != nil || !ok || latest.ID != newer.ID {
		t.Fatal("old ID read replaced latest")
	}
	b.retain(newer)
	if len(b.order) != 256 {
		t.Fatal("duplicate identity grew cache")
	}
	b.lookup = func(func(seam.BillingReport) bool) (seam.BillingReport, bool, error) {
		return seam.BillingReport{}, false, errors.New("synthetic unreadable authority")
	}
	if _, err := b.snapshot("missing", "missing", "missing", "missing"); err == nil {
		t.Fatal("lookup failure hidden")
	}
	t.Log("1,024 distinct windows/configurations; globally <=256 owned bodies/latest/attempt entries; active value, exact ID, compact view and dedup preserved")
}
