package palace

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palacecitations"
)

// Only existing types are used for the page payload so this same fixture can
// run at the original commit and demonstrate its actual tool refusals.
type testedCitationPage struct {
	Next                         string `json:"next_cursor"`
	VisibleTotal                 int    `json:"visible_total"`
	OutOfScope                   *int   `json:"out_of_scope"`
	Forward, Backlinks, Dangling []seam.PalaceCitationsPosting
	Drift                        []struct {
		Database       string
		MissingTotal   int `json:"missing_total"`
		ExtraTotal     int `json:"extra_total"`
		Missing, Extra []seam.PalaceCitationsPosting
	}
}

func runCitationPage(t *testing.T, ctx context.Context, handler tools.RichHandler, action string, names []string, limit int, cursor string, extras map[string]any) (testedCitationPage, error) {
	t.Helper()
	args := map[string]any{"action": action, "databases": names}
	if limit != 0 {
		args["limit"] = limit
	}
	if cursor != "" {
		args["cursor"] = cursor
	}
	for k, v := range extras {
		args[k] = v
	}
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	got, err := handler(ctx, tools.ToolCall{Name: palacecitations.FamilyName, Arguments: raw})
	if err != nil {
		return testedCitationPage{}, err
	}
	if got.IsError {
		t.Fatalf("tool returned error: %s", got.Content)
	}
	var reply struct {
		Citations testedCitationPage `json:"citations"`
	}
	if err := json.Unmarshal([]byte(got.Content), &reply); err != nil {
		t.Fatal(err)
	}
	return reply.Citations, nil
}

func TestCitationDriftStreamsBeyondProjectionRetention(t *testing.T) {
	ctx, store, names := citationSummaryFixture(t)
	const sources, targets = 1301, 64
	subject := citationSummaryReferences("db01", targets)
	seedLegacyCitationSummary(t, store, "db01", targets, func(int) string { return "target" })
	seedLegacyCitationSummary(t, store, "prime", sources, func(int) string { return subject })
	handler := palacecitations.Handler(NewCitationsService(store, nil))
	// No limit specified: the old implementation fails in computation before
	// it can encode anything; the new one applies the default page limit.
	pre, err := runCitationPage(t, ctx, handler, "drift", names, 0, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if pre.Next == "" || len(pre.Drift) != 24 {
		t.Fatalf("first page has %d groups, next=%t", len(pre.Drift), pre.Next != "")
	}
	cross := pre.Drift[23]
	if cross.MissingTotal != sources*targets || len(cross.Missing) != 50 || pre.Drift[22].Database != "prime" ||
		pre.Drift[22].MissingTotal != sources*targets {
		t.Fatalf("first page: cross total=%d rows=%d; prime total=%d", cross.MissingTotal, len(cross.Missing), pre.Drift[22].MissingTotal)
	}
	next, err := runCitationPage(t, ctx, handler, "drift", names, 100, pre.Next, nil)
	if err != nil {
		t.Fatal(err)
	}
	cross = next.Drift[23]
	if cross.MissingTotal != sources*targets || len(cross.Missing) != 100 || cross.Missing[0].Source.ID != 1 || cross.Missing[0].Target.ID != 51 || next.Next == "" {
		t.Fatalf("second page: total=%d rows=%d first=%+v next=%t", cross.MissingTotal, len(cross.Missing), cross.Missing[0], next.Next != "")
	}
	// With no edits to memory, a crosslink-only commit also makes drift stale.
	store.mu.Lock()
	state, err := store.crosslinkStateLocked().clone()
	if err == nil {
		state.revision++
		err = store.commitCrosslinkStateLocked(state)
	}
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runCitationPage(t, ctx, handler, "drift", names, 100, next.Next, nil); err == nil || !strings.Contains(err.Error(), "ERR-GENERATION-STALE") {
		t.Fatalf("crosslink-only change with cursor: %v; want typed stale", err)
	}
}

func TestCitationPagesExhaustExactlyAndRejectStale(t *testing.T) {
	ctx, store, names := citationSummaryFixture(t)
	const sources = 1303
	seedLegacyCitationSummary(t, store, "prime", sources+1, func(id int) string {
		if id == 1 {
			return "target"
		}
		return fmt.Sprintf("prime:1 prime:%d db01:9999", sources+100+id)
	})
	// Only prime is named: db01 is recognized in text but out of scope,
	// never treated as a known dangling target.
	names = names[:1]
	handler := palacecitations.Handler(NewCitationsService(store, nil))
	driftCursor := ""
	for seen := 0; ; {
		page, err := runCitationPage(t, ctx, handler, "drift", names, 100, driftCursor, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Drift) != 2 || page.Drift[0].MissingTotal != sources || page.Drift[0].ExtraTotal != 0 || len(page.Drift[0].Missing) > 100 {
			t.Fatalf("unexpected page: %+v", page)
		}
		for _, row := range page.Drift[0].Missing {
			seen++
			if row.Source.ID != int64(seen+1) || row.Target.ID != 1 || !row.Resolved {
				t.Fatalf("missing row %d: %+v", seen, row)
			}
		}
		if page.Next == "" {
			if seen != sources {
				t.Fatalf("all pages contained %d entries, want %d", seen, sources)
			}
			break
		}
		if page.Next == driftCursor || seen >= sources {
			t.Fatal("invalid cursor at end of drift")
		}
		driftCursor = page.Next
	}
	first, err := runCitationPage(t, ctx, handler, "dangling", names, 2, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := runCitationPage(t, ctx, handler, "dangling", names, 2, first.Next, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.VisibleTotal != sources || first.Next == "" || len(first.Dangling) != 2 || len(second.Dangling) != 2 ||
		first.Dangling[0].Source.ID != 2 || first.Dangling[0].Resolution != "dangling" ||
		first.Dangling[0].Target.Database != "prime" || second.Dangling[0].Source.ID != 4 || second.Next == "" {
		t.Fatalf("dangling pages: %+v / %+v", first, second)
	}
	citationSaveMemory(t, ctx, store, "cursor-mutation", "prime", 0, "", "new memory", "body")
	if _, err := runCitationPage(t, ctx, handler, "dangling", names, 2, second.Next, nil); err == nil || !strings.Contains(err.Error(), "ERR-GENERATION-STALE") {
		t.Fatalf("changed memory with cursor: %v; want typed stale", err)
	}
}

func TestCitationForwardAndBacklinksCursors(t *testing.T) {
	ctx, store, names := citationSummaryFixture(t)
	names = names[:1]
	seedLegacyCitationSummary(t, store, "prime", 5, func(id int) string {
		switch id {
		case 4:
			return "prime:3 prime:1 prime:2"
		case 5:
			return "prime:1"
		}
		return "target"
	})
	handler := palacecitations.Handler(NewCitationsService(store, nil))
	for _, action := range []string{"forward", "backlinks"} {
		id := 1
		if action == "forward" {
			id = 4
		}
		args := map[string]any{"database": "prime", "memory_id": id}
		first, err := runCitationPage(t, ctx, handler, action, names, 1, "", args)
		if err != nil {
			t.Fatal(err)
		}
		if first.Next == "" {
			t.Fatalf("%s first page lacks a cursor", action)
		}
		last, err := runCitationPage(t, ctx, handler, action, names, 2, first.Next, args)
		if err != nil {
			t.Fatal(err)
		}
		if last.Next != "" {
			t.Fatalf("%s last page contains a cursor", action)
		}
		if action == "forward" {
			if first.VisibleTotal != 3 || len(first.Forward) != 1 || len(last.Forward) != 2 ||
				first.Forward[0].Target.ID != 3 || last.Forward[0].Target.ID != 1 || last.Forward[1].Target.ID != 2 {
				t.Fatalf("forward order: %+v / %+v", first, last)
			}
		} else if first.VisibleTotal != 2 || len(first.Backlinks) != 1 || len(last.Backlinks) != 1 ||
			first.Backlinks[0].Source.ID != 4 || last.Backlinks[0].Source.ID != 5 {
			t.Fatalf("backlinks order: %+v / %+v", first, last)
		}
	}
}

func TestCitationDriftPagesPastToolResultBound(t *testing.T) {
	ctx, store, names := citationSummaryFixture(t)
	names = names[:7]
	const sources = 1301
	seedLegacyCitationSummary(t, store, "prime", sources+3, func(id int) string {
		if id <= 3 {
			return "target"
		}
		return "prime:1 prime:2 prime:3"
	})
	handler := palacecitations.Handler(NewCitationsService(store, nil))
	page, err := runCitationPage(t, ctx, handler, "drift", names, 0, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	row := page.Drift[len(names)-1]
	if page.Next == "" || row.Database != "prime" || row.MissingTotal != 3*sources || len(row.Missing) != 50 {
		t.Fatalf("page total=%d; count=%d; cursor=%t", row.MissingTotal, len(row.Missing), page.Next != "")
	}
}
