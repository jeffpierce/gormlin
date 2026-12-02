package browser

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
)

type readWitness struct {
	t      *testing.T
	logs   *lockedLog
	clock  *fakeClock
	store  *readsnap.Store
	server *httptest.Server
	edge   *witnessEdge
}

func (w *readWitness) family(tab *cdpTab, owner string) (*Family, *witnessDOM) {
	d := &witnessDOM{tab: tab, owner: owner}
	return &Family{DOM: d, Host: witnessHost{dom: d}, Snapshots: w.store,
		AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil }}, d
}

func (w *readWitness) logf(format string, args ...any) { w.t.Logf("WITNESS | "+format, args...) }

// TestReadPageWitness drives the real Family handler (read_page,
// read_accessibility_tree, click_selector) with the real dom extraction and
// readsnap store against pages in headless Edge. GORMLIN_READPAGE_WITNESS=1
// runs the local fixtures; GORMLIN_READPAGE_WITNESS_PUBLIC=1 adds Wikipedia
// World_War_II and the WHATWG HTML spec, each loaded once.
func TestReadPageWitness(t *testing.T) {
	if os.Getenv("GORMLIN_READPAGE_WITNESS") != "1" {
		t.Skip("set GORMLIN_READPAGE_WITNESS=1 to drive headless Edge")
	}
	logs := &lockedLog{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(previous)
	clock := &fakeClock{now: time.Now()}
	clock.tick()
	w := &readWitness{t: t, logs: logs, clock: clock, store: readsnap.New(readsnap.Options{Now: clock.Now}),
		server: httptest.NewServer(http.HandlerFunc(readWitnessFixture)), edge: launchReadWitnessEdge(t)}
	defer w.server.Close()

	tabA := w.edge.openTab(t, "a")
	famA, _ := w.family(tabA, "tab:1")
	w.wholePage(tabA, famA)
	w.chatTail(tabA, famA)
	w.selectors(tabA, famA)
	w.sizeLimit(tabA, famA)
	w.cursorRefusals(tabA, famA)
	w.itemsPaging(tabA, famA)
	w.headlessPath(famA)
	w.siblingLiveness(tabA, famA)
	if os.Getenv("GORMLIN_READPAGE_WITNESS_PUBLIC") == "1" {
		w.publicPages(tabA, famA)
	}
	if strings.Contains(logs.all(), "ZQXMARK") {
		t.Errorf("page text reached the log")
	}
	w.logf("LOGS | %d bytes of JSON log captured; fixture marker ZQXMARK present in log: %v", len(logs.all()), strings.Contains(logs.all(), "ZQXMARK"))
}

// (i) a >300K-character page paged to the end equals one full extraction.
func (w *readWitness) wholePage(tab *cdpTab, f *Family) {
	t := w.t
	tab.navigate(t, w.server.URL+"/big")
	first := dispatch(t, w.logs, f, map[string]any{"action": "read_page"})
	if first.err != nil {
		t.Fatalf("(i) first read: %v", first.err)
	}
	info, debug := levels(first.lines)
	pages := pageAll(t, w.logs, f, map[string]any{"action": "read_page"}, first, "next_cursor")
	joined, ok := contiguous(pages)
	full, err := dom.NativeExtract(context.Background(), tab.bridge, dom.ExtractRequest{Kind: dom.ExtractKindText}, nil)
	if err != nil {
		t.Fatalf("(i) reference extraction: %v", err)
	}
	units := len(utf16.Encode([]rune(full.Text)))
	served, _ := levels(pages[1].lines)
	w.logf("(i) /big text | pages=%d total_chars=%d reference_units=%d joined_equals_full_extraction=%v contiguous=%v last_has_next=%v first_has_prev=%v "+
		"| deep_text_present=%v deep_skipped=%d walk_ms=%d chunks=%d | first call logs: %s (+%d DEBUG) | cursor call logs: %s",
		len(pages), first.num("total_chars"), units, joined == full.Text, ok, pages[len(pages)-1].str("next_cursor") != "",
		first.str("prev_cursor") != "", strings.Contains(joined, "DEEPTEXT"), full.Stats.DeepTextNodesSkipped,
		full.Stats.WalkMS, full.Stats.Chunks, info, debug, served)
	if joined != full.Text || !ok || first.num("total_chars") != units || units <= 300000 {
		t.Errorf("(i) paging is not the whole page")
	}
	at := dispatch(t, w.logs, f, map[string]any{"action": "read_page", "offset": 250000})
	w.logf("(i) offset=250000 | position=%d end=%d has_prev=%v has_next=%v served_from=%s", at.num("position"), at.num("end"),
		at.str("prev_cursor") != "", at.str("next_cursor") != "", at.str("served_from"))
}

var chatID = regexp.MustCompile(`m(\d{5}) `)

// (ii) a chat that keeps growing: from_end tail, walk back to the start.
func (w *readWitness) chatTail(tab *cdpTab, f *Family) {
	t := w.t
	tab.navigate(t, w.server.URL+"/chat")
	time.Sleep(time.Second)
	liveBefore, _ := tab.evaluate(`String(document.querySelectorAll("#thread .msg").length)`)
	base := map[string]any{"action": "read_page"}
	tail := dispatch(t, w.logs, f, map[string]any{"action": "read_page", "selector": "#thread", "from_end": true})
	if tail.err != nil {
		t.Fatalf("(ii) tail: %v", tail.err)
	}
	pages := []witnessCall{tail}
	for current := tail; current.str("prev_cursor") != ""; {
		time.Sleep(250 * time.Millisecond) // the page grows by ~1 message between pages
		current = dispatch(t, w.logs, f, map[string]any{"action": "read_page", "cursor": current.str("prev_cursor")})
		if current.err != nil {
			t.Fatalf("(ii) prev page: %v", current.err)
		}
		pages = append(pages, current)
	}
	joined, ok := contiguous(reversed(pages))
	ids := chatID.FindAllStringSubmatch(joined, -1)
	sequential := len(ids) > 0
	for i, id := range ids {
		if id[1] != fmt.Sprintf("%05d", i) {
			sequential = false
			break
		}
	}
	liveAfter, _ := tab.evaluate(`String(document.querySelectorAll("#thread .msg").length)`)
	lastTail := ""
	if len(ids) > 0 {
		lastTail = ids[len(ids)-1][1]
	}
	w.logf("(ii) /chat from_end | tail position=%d end=%d total_chars=%d match_count=%v | pages back to 0: %d, first_page_position=%d contiguous=%v "+
		"| messages in snapshot=%d sequential_no_dup_no_skip=%v last=m%s | live messages before=%s after=%s (DOM grew during paging, snapshot unchanged)",
		tail.num("position"), tail.num("end"), tail.num("total_chars"), tail.payload["match_count"], len(pages),
		pages[len(pages)-1].num("position"), ok, len(ids), sequential, lastTail, liveBefore, liveAfter)
	if !ok || !sequential || tail.num("end") != tail.num("total_chars") || pages[len(pages)-1].num("position") != 0 {
		t.Errorf("(ii) tail walk is not consistent")
	}
	forward := dispatch(t, w.logs, f, map[string]any{"action": "read_page", "selector": "#thread"})
	fpages := pageAll(t, w.logs, f, base, forward, "next_cursor")
	fjoined, fok := contiguous(fpages)
	fids := chatID.FindAllStringSubmatch(fjoined, -1)
	w.logf("(ii) /chat forward | pages=%d contiguous=%v messages=%d total_chars=%d joined_units=%d",
		len(fpages), fok, len(fids), forward.num("total_chars"), len(utf16.Encode([]rune(fjoined))))
}

// (iii) selector scoping and a no-match.
func (w *readWitness) selectors(tab *cdpTab, f *Family) {
	t := w.t
	tab.navigate(t, w.server.URL+"/scoped")
	for _, selector := range []string{"#thread", ".item", "#nope", "##bad"} {
		c := dispatch(t, w.logs, f, map[string]any{"action": "read_page", "selector": selector})
		info, _ := levels(c.lines)
		if c.err != nil {
			w.logf("(iii) selector %q | error %v | logs: %s", selector, c.err, info)
			continue
		}
		w.logf("(iii) selector %q | match_count=%v selector=%v content_chars=%d total_chars=%d | logs: %s", selector,
			c.payload["match_count"], c.payload["selector"], len(c.str("content")), c.num("total_chars"), info)
	}
}

// (iv) a page over 8 MiB is refused with size_limit, never cut.
func (w *readWitness) sizeLimit(tab *cdpTab, f *Family) {
	tab.navigate(w.t, w.server.URL+"/huge")
	c := dispatch(w.t, w.logs, f, map[string]any{"action": "read_page"})
	info, _ := levels(c.lines)
	w.logf("(iv) /huge | error %v | logs: %s", c.err, info)
	if c.err == nil || !strings.Contains(c.err.Error(), CodeSizeLimit) {
		w.t.Errorf("(iv) expected %s", CodeSizeLimit)
	}
}
