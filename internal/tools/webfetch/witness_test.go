package webfetch

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// TestFetchPageWitness drives the real fetch_page handler (gate, snapshot
// store, cursor wire, reply) with the real dom extraction against real pages
// in headless Edge over CDP (cdpOpener stands in for cefFetchOpener, which
// needs the running app). GORMLIN_FETCH_WITNESS=1 runs local fixtures;
// GORMLIN_FETCH_WITNESS_PUBLIC=1 adds Wikipedia World_War_II, loaded twice.
func TestFetchPageWitness(t *testing.T) {
	if os.Getenv("GORMLIN_FETCH_WITNESS") != "1" {
		t.Skip("set GORMLIN_FETCH_WITNESS=1 to drive headless Edge")
	}
	tap := &logTap{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(tap, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(old) })
	server := httptest.NewServer(http.HandlerFunc(witnessFixture))
	defer server.Close()
	o := launchCDPOpener(t)
	g := newGate()
	clock := &witnessClock{}
	store := readsnap.New(readsnap.Options{Now: clock.now})
	h := handler(o, g, nil, store)
	a := asAgent("witness-a")

	// (i)+(ii) whole page forward, cursor pages take no gate slot and open nothing.
	readAll(t, a, h, o, g, tap, "fixture /long", server.URL+"/long", 0)
	public := os.Getenv("GORMLIN_FETCH_WITNESS_PUBLIC") == "1"
	if public {
		readAll(t, a, h, o, g, tap, "wikipedia World_War_II", "https://en.wikipedia.org/wiki/World_War_II", 0)
	}
	// (iii) from_end, then prev_cursor back to position 0.
	readBack(t, a, h, o, "fixture /long", server.URL+"/long")
	if public {
		readBack(t, a, h, o, "wikipedia World_War_II", "https://en.wikipedia.org/wiki/World_War_II")
	}
	// (iv) selector scoping and a no-match.
	for _, sel := range []string{"#thread", ".item", "#nope"} {
		r := fetchCall(a, t, h, map[string]any{"url": server.URL + "/scoped", "selector": sel})
		if sel == "#nope" {
			t.Logf("WITNESS iv | selector %q | error=%v err=%v", sel, r.isErr, r.err)
			if !r.isErr || r.err["code"] != readsnap.CodeSelectorNoMatch {
				t.Errorf("no-match not typed: %v", r.raw)
			}
			continue
		}
		t.Logf("WITNESS iv | selector %q | %s | text=%q total=%s", sel, r.fields["selector_line"], r.text, r.fields["total_chars"])
	}
	// (v) a page over the 8 MiB cap.
	mark := tap.mark()
	r := fetchCall(a, t, h, map[string]any{"url": server.URL + "/huge"})
	t.Logf("WITNESS v | /huge | error=%v err=%v", r.isErr, r.err)
	for _, l := range tap.since(mark, "browser extraction refused", "web_fetch finished") {
		t.Logf("WITNESS v | log %s", l)
	}
	if !r.isErr || r.err["code"] != readsnap.CodeSizeLimit {
		t.Errorf("size_limit not typed: %s", r.raw)
	}
	staleAndInvalid(t, a, h, o, g, clock, server.URL)
	sibling(t, a, h, o, g, server.URL)
}

// readAll fetches url, follows next_cursor to the end, and checks the pages
// joined equal the one whole extraction, with the exact total.
func readAll(t *testing.T, ctx context.Context, h tools.RichHandler, o *cdpOpener, g *gate, tap *logTap, label, url string, limit int) string {
	args := map[string]any{"url": url}
	if limit > 0 {
		args["limit"] = limit
	}
	mark0 := tap.mark()
	first := fetchCall(ctx, t, h, args)
	if first.isErr {
		t.Fatalf("%s: %s", label, first.raw)
	}
	for _, l := range tap.since(mark0, "web_fetch started", "web_fetch finished", "browser read snapshot taken", "browser extraction completed") {
		t.Logf("WITNESS i | %s | fresh-fetch log %s", label, l)
	}
	o.lastMu.Lock()
	full := o.last.Text
	stats := o.last.Stats
	o.lastMu.Unlock()
	starts, _, _ := g.counters()
	opens, closes := o.opens.Load(), o.closes.Load()
	mark := tap.mark()
	var joined strings.Builder
	joined.WriteString(first.text)
	pages, cur, began := 1, first, time.Now()
	for cur.next != "" {
		cur = fetchCall(ctx, t, h, map[string]any{"cursor": cur.next})
		if cur.isErr {
			t.Fatalf("%s page %d: %s", label, pages+1, cur.raw)
		}
		joined.WriteString(cur.text)
		pages++
	}
	starts2, running, waiting := g.counters()
	same := joined.String() == sanitized(full)
	t.Logf("WITNESS i | %s | pages=%d total_chars=%s extraction_units=%d extraction_bytes=%d joined_equals_extraction=%v last_page=%v walk_ms=%d visited=%d chunks=%d deep_text_nodes_skipped=%d cursor_pages_ms=%d",
		label, pages, first.fields["total_chars"], units(full), len(full), same, cur.last, stats.WalkMS, stats.VisitedNodes, stats.Chunks, stats.DeepTextNodesSkipped, time.Since(began).Milliseconds())
	t.Logf("WITNESS ii | %s | %d cursor pages: gate starts %d->%d running=%d waiting=%d; browser opens %d->%d closes %d->%d",
		label, pages-1, starts, starts2, running, waiting, opens, o.opens.Load(), closes, o.closes.Load())
	served := tap.since(mark, "web_fetch page served from snapshot")
	if len(served) > 0 {
		t.Logf("WITNESS ii | %s | %d 'page served' lines; first: %s", label, len(served), served[0])
	}
	if !same || first.fields["total_chars"] != itoa(units(full)) || starts2 != starts || o.opens.Load() != opens || len(served) != pages-1 {
		t.Errorf("%s: joined=%v total=%s/%d starts %d->%d opens %d->%d served=%d", label, same, first.fields["total_chars"], units(full), starts, starts2, opens, o.opens.Load(), len(served))
	}
	return first.next
}

// readBack takes the last page with from_end and walks prev_cursor to 0.
func readBack(t *testing.T, ctx context.Context, h tools.RichHandler, o *cdpOpener, label, url string) {
	last := fetchCall(ctx, t, h, map[string]any{"url": url, "from_end": true})
	if last.isErr {
		t.Fatalf("%s from_end: %s", label, last.raw)
	}
	o.lastMu.Lock()
	full := o.last.Text
	o.lastMu.Unlock()
	parts, cur := []string{last.text}, last
	for cur.prev != "" {
		cur = fetchCall(ctx, t, h, map[string]any{"cursor": cur.prev})
		if cur.isErr {
			t.Fatalf("%s back: %s", label, cur.raw)
		}
		parts = append([]string{cur.text}, parts...)
	}
	same := strings.Join(parts, "") == sanitized(full)
	t.Logf("WITNESS iii | %s | from_end page position=%s end=%s total=%s last_page=%v; %d pages back to position=%s (prev absent=%v); joined_equals_extraction=%v",
		label, last.fields["position"], last.fields["end"], last.fields["total_chars"], last.last, len(parts), cur.fields["position"], cur.prev == "", same)
	if !same || cur.fields["position"] != "0" || !last.last {
		t.Errorf("%s: back walk failed", label)
	}
}

// staleAndInvalid: (vi) cursor_stale by TTL (pushed clock) and by eviction,
// cursor_invalid for forged, edited and foreign cursors.
func staleAndInvalid(t *testing.T, ctx context.Context, h tools.RichHandler, o *cdpOpener, g *gate, clock *witnessClock, base string) {
	page := fetchCall(ctx, t, h, map[string]any{"url": base + "/long"})
	cur := page.next
	forged := cur[:len(cur)-3] + flip(cur[len(cur)-3:])
	id := strings.Split(cur, ".")[1]
	edited := strings.Replace(cur, id, "00000000-0000-4000-8000-000000000000", 1)
	cases := []struct {
		label string
		ctx   context.Context
		args  map[string]any
	}{
		{"forged signature", ctx, map[string]any{"cursor": forged}},
		{"edited fetch id", ctx, map[string]any{"cursor": edited}},
		{"another agent", asAgent("witness-b"), map[string]any{"cursor": cur}},
		{"garbage", ctx, map[string]any{"cursor": "not-a-cursor"}},
		{"cursor plus url", ctx, map[string]any{"cursor": cur, "url": base + "/long"}},
	}
	for _, c := range cases {
		r := fetchCall(c.ctx, t, h, c.args)
		t.Logf("WITNESS vi | %s | code=%v reason=%v", c.label, r.err["code"], r.err["reason"])
	}
	if ok := fetchCall(ctx, t, h, map[string]any{"cursor": cur}); ok.isErr {
		t.Errorf("valid cursor refused before TTL: %s", ok.raw)
	}
	clock.add(11 * time.Minute)
	r := fetchCall(ctx, t, h, map[string]any{"cursor": cur})
	t.Logf("WITNESS vi | after idle TTL (clock +11m) | code=%v reason=%v snapshot_id=%v", r.err["code"], r.err["reason"], r.err["snapshot_id"])
	if r.err["code"] != readsnap.CodeCursorStale || r.err["reason"] != string(readsnap.ReasonExpired) {
		t.Errorf("TTL: %s", r.raw)
	}
	// Eviction: a store held to 600 KB total, so the third ~250 KB snapshot evicts the first.
	small := handler(o, g, nil, readsnap.New(readsnap.Options{MaxStoreBytes: 600_000}))
	firsts := []string{}
	for _, p := range []string{"/long", "/long2", "/long"} {
		firsts = append(firsts, fetchCall(ctx, t, small, map[string]any{"url": base + p}).next)
	}
	r = fetchCall(ctx, t, small, map[string]any{"cursor": firsts[0]})
	t.Logf("WITNESS vi | eviction (store total 600 KB, 3 snapshots) | first cursor: code=%v reason=%v; newest still served=%v",
		r.err["code"], r.err["reason"], !fetchCall(ctx, t, small, map[string]any{"cursor": firsts[2]}).isErr)
	if r.err["code"] != readsnap.CodeCursorStale || r.err["reason"] != string(readsnap.ReasonEvicted) {
		t.Errorf("eviction: %s", r.raw)
	}
}

// sibling: (vii) while a ~7.9 MB snapshot is held and paged, another fetch works.
func sibling(t *testing.T, ctx context.Context, h tools.RichHandler, o *cdpOpener, g *gate, base string) {
	big := fetchCall(ctx, t, h, map[string]any{"url": base + "/near", "limit": pageMaxChars})
	if big.isErr {
		t.Fatalf("near: %s", big.raw)
	}
	var wg sync.WaitGroup
	pages, failed := 1, 0
	wg.Add(1)
	go func() {
		defer wg.Done()
		for cur := big; cur.next != ""; pages++ {
			if cur = fetchCall(ctx, t, h, map[string]any{"cursor": cur.next}); cur.isErr {
				failed++
				return
			}
		}
	}()
	began := time.Now()
	small := fetchCall(ctx, t, h, map[string]any{"url": base + "/small"})
	took := time.Since(began)
	wg.Wait()
	starts, running, waiting := g.counters()
	t.Logf("WITNESS vii | /near held: total_chars=%s snapshot paged in %d pages (%d failed) | sibling /small: error=%v text=%q in %d ms | gate starts=%d running=%d waiting=%d opens=%d closes=%d",
		big.fields["total_chars"], pages, failed, small.isErr, small.text, took.Milliseconds(), starts, running, waiting, o.opens.Load(), o.closes.Load())
	if small.isErr || failed > 0 {
		t.Errorf("sibling liveness failed")
	}
}

func flip(s string) string {
	b := []byte(s)
	if b[0] == 'A' {
		b[0] = 'B'
	} else {
		b[0] = 'A'
	}
	return string(b)
}

func itoa(n int) string { return strconv.Itoa(n) }
