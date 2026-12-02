package palace

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools/palacecitations"
)

func TestDanglingPagesReportAllUncheckedTargets(t *testing.T) {
	ctx, store, names := citationSummaryFixture(t)
	seedLegacyCitationSummary(t, store, "prime", 3, func(int) string {
		return "prime:9999 db01:1 db01:2 db01:2"
	})
	seedLegacyCitationSummary(t, store, "db01", 2, func(int) string { return "target" })
	handler := palacecitations.Handler(NewCitationsService(store, nil))
	cursor := ""
	for i := 1; i <= 3; i++ {
		page, err := runCitationPage(t, ctx, handler, "dangling", names[:1], 1, cursor, nil)
		if err != nil {
			t.Fatal(err)
		}
		if page.OutOfScope == nil || *page.OutOfScope != 6 || page.VisibleTotal != 3 ||
			len(page.Dangling) != 1 || page.Dangling[0].Source.ID != int64(i) || page.Dangling[0].Target.Database != "prime" ||
			(page.Next != "") != (i < 3) {
			t.Fatalf("page %d: %+v; want 3 dangling, 6 unchecked, and exactly this source", i, page)
		}
		cursor = page.Next
	}
	full, err := runCitationPage(t, ctx, handler, "dangling", names[:2], 1, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if full.OutOfScope == nil || *full.OutOfScope != 0 || full.VisibleTotal != 3 {
		t.Fatalf("expanded scope: %+v; want explicit zero unchecked", full)
	}
	seedLegacyCitationSummary(t, store, "prime", 3, func(int) string { return "db01:1" })
	unchecked, err := runCitationPage(t, ctx, handler, "dangling", names[:1], 1, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if unchecked.OutOfScope == nil || *unchecked.OutOfScope != 3 || unchecked.VisibleTotal != 0 || len(unchecked.Dangling) != 0 {
		t.Fatalf("unchecked-only scope: %+v; want 0 dangling but 3 unchecked", unchecked)
	}
}

func TestCitationDriftPageLogsOneInfoSummary(t *testing.T) {
	ctx, store, names := citationSummaryFixture(t)
	seedLegacyCitationSummary(t, store, "prime", 3, func(id int) string {
		if id == 1 {
			return "target"
		}
		return "prime:1"
	})
	var logs strings.Builder
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store.log = log
	handler := palacecitations.Handler(NewCitationsService(store, log))
	first, err := runCitationPage(t, ctx, handler, "drift", names, 1, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if i == 1 {
			logs.Reset()
			if _, err := runCitationPage(t, ctx, handler, "drift", names, 1, first.Next, nil); err != nil {
				t.Fatal(err)
			}
		}
		output := logs.String()
		if strings.Count(output, "level=INFO") != 1 ||
			strings.Count(output, "level=DEBUG") != len(names)+1 {
			t.Fatalf("page %d diagnostics: %d INFO, %d DEBUG\n%s", i+1, strings.Count(output, "level=INFO"), strings.Count(output, "level=DEBUG"), output)
		}
		for _, detail := range []string{"operation=projection_acquire_set", "operation=projection_generation",
			"action=drift", "scope_size=23", "rows=1", "visible_total=2", "missing_total=2", "extra_total=0", "duration_ms="} {
			if !strings.Contains(output, detail) {
				t.Fatalf("missing %s from %s", detail, output)
			}
		}
	}
}
