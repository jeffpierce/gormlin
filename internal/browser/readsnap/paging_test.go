package readsnap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *syncBuf) Write(p []byte) (int, error) { w.mu.Lock(); defer w.mu.Unlock(); return w.b.Write(p) }
func (w *syncBuf) String() string              { w.mu.Lock(); defer w.mu.Unlock(); return w.b.String() }

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Add(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }
func newClock() *fakeClock               { return &fakeClock{t: time.Date(2026, 12, 1, 22, 30, 0, 0, time.UTC)} }
func testStore(opt Options) (*Store, *syncBuf) {
	buf := &syncBuf{}
	opt.Logger = slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return New(opt), buf
}

// mixed builds text with ASCII, BMP and astral (surrogate pair) runes.
func mixed(r *rand.Rand, n int) string {
	pool := []rune{'a', 'b', ' ', '\n', 'é', '中', '😀', '𝄞', 0xFFFD}
	var sb strings.Builder
	for i := 0; i < n; i++ {
		sb.WriteRune(pool[r.Intn(len(pool))])
	}
	return sb.String()
}

func u16len(s string) int { return len(utf16.Encode([]rune(s))) }

// walkAll follows next_cursor (or prev_cursor when back) to the end.
func walkAll(t *testing.T, s *Store, first Page, owner, kind string, back bool) []Page {
	t.Helper()
	pages := []Page{first}
	for p := first; ; {
		c := p.NextCursor
		if back {
			c = p.PrevCursor
		}
		if c == "" {
			return pages
		}
		var err error
		if p, err = s.Page(PageRequest{Owner: owner, Kind: kind, Cursor: c}); err != nil {
			t.Fatalf("page: %v", err)
		}
		if len(pages) > 100000 {
			t.Fatal("paging does not advance")
		}
		pages = append(pages, p)
	}
}

// The wire promise: forward pages tile the text exactly, prev_cursor walks back
// to position 0 tiling it again, totals are exact UTF-16 counts, and no page
// starts or ends inside a surrogate pair.
func TestTextPagesTileExactlyAndCutSurrogateSafe(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	s, _ := testStore(Options{})
	for trial := 0; trial < 60; trial++ {
		text := mixed(r, r.Intn(3000))
		limit := 1 + r.Intn(9)
		if trial%5 == 0 {
			limit = 1 + r.Intn(2000)
		}
		want := u16len(text)
		first, err := s.PutText(PutRequest{Owner: "tab", Kind: "read_page.text", Limit: limit}, text)
		if err != nil {
			t.Fatal(err)
		}
		var fw strings.Builder
		for _, p := range walkAll(t, s, first, "tab", "read_page.text", false) {
			checkTextPage(t, p, want, limit)
			fw.WriteString(p.Text)
		}
		if fw.String() != text {
			t.Fatalf("trial %d limit %d: forward pages do not concatenate to the content", trial, limit)
		}
		last, err := s.PutText(PutRequest{Owner: "tab", Kind: "read_page.text", Limit: limit, FromEnd: true}, text)
		if err != nil || last.End != want || last.NextCursor != "" {
			t.Fatalf("from_end: end=%d want %d next=%q err=%v", last.End, want, last.NextCursor, err)
		}
		back := walkAll(t, s, last, "tab", "read_page.text", true)
		var bw strings.Builder
		for i := len(back) - 1; i >= 0; i-- {
			checkTextPage(t, back[i], want, limit)
			bw.WriteString(back[i].Text)
		}
		if bw.String() != text || back[len(back)-1].Position != 0 {
			t.Fatalf("trial %d limit %d: prev_cursor walk does not tile back to 0", trial, limit)
		}
	}
}

func checkTextPage(t *testing.T, p Page, total, limit int) {
	t.Helper()
	if p.Total != total {
		t.Fatalf("total %d, want exact %d", p.Total, total)
	}
	if !utf8.ValidString(p.Text) || u16len(p.Text) != p.Count || p.ContentBytes != len(p.Text) {
		t.Fatalf("page [%d,%d) count %d does not match its text", p.Position, p.End, p.Count)
	}
	if p.Count > limit && !(limit == 1 && p.Count == 2) {
		t.Fatalf("page of %d units exceeds limit %d", p.Count, limit)
	}
	if (p.Position == 0) != (p.PrevCursor == "") || (p.End == total) != (p.NextCursor == "") {
		t.Fatalf("cursor presence wrong at [%d,%d) of %d", p.Position, p.End, total)
	}
}

// The default text page is 20,000 UTF-16 units and a cut that would split a
// pair at that boundary backs off by one unit, as native_scripts_page.go does.
func TestDefaultTextPageBacksOffSplitPair(t *testing.T) {
	s, _ := testStore(Options{})
	text := strings.Repeat("a", DefaultTextPageUnits-1) + "😀" + "tail"
	p, err := s.PutText(PutRequest{Owner: "tab", Kind: "k"}, text)
	if err != nil {
		t.Fatal(err)
	}
	if p.End != DefaultTextPageUnits-1 || p.Total != DefaultTextPageUnits+5 {
		t.Fatalf("end %d total %d", p.End, p.Total)
	}
	n, _ := s.Page(PageRequest{Owner: "tab", Kind: "k", Cursor: p.NextCursor})
	if n.Text != "😀tail" || n.Position != DefaultTextPageUnits-1 {
		t.Fatalf("next page %q at %d", n.Text, n.Position)
	}
	// A caller offset inside a pair moves past the pair, as the JS start++ does.
	m, _ := s.PutText(PutRequest{Owner: "tab", Kind: "k", Position: 1}, "😀abc")
	if m.Text != "abc" || m.Position != 2 || m.Total != 5 {
		t.Fatalf("mid-pair offset page %q at %d of %d", m.Text, m.Position, m.Total)
	}
}

func TestItemPagesTileAndOversizeServedAlone(t *testing.T) {
	s, _ := testStore(Options{})
	var items []json.RawMessage
	for i := 0; i < 700; i++ {
		v := fmt.Sprintf(`{"i":%d,"t":%q}`, i, strings.Repeat("x", i%97))
		if i == 300 {
			v = fmt.Sprintf(`{"big":%q}`, strings.Repeat("y", ItemPageBudgetBytes+10))
		}
		items = append(items, json.RawMessage(v))
	}
	first, err := s.PutItems(PutRequest{Owner: "tab", Kind: "read_page.elements", Limit: 50}, items)
	if err != nil {
		t.Fatal(err)
	}
	next := 0
	sawOversize := false
	for _, p := range walkAll(t, s, first, "tab", "read_page.elements", false) {
		if p.Total != 700 || p.Position != next || p.Count > 50 || p.Count == 0 {
			t.Fatalf("page [%d,%d) total %d after %d", p.Position, p.End, p.Total, next)
		}
		if p.OversizeItem {
			sawOversize = true
			if p.Count != 1 || p.Position != 300 {
				t.Fatalf("oversize page [%d,%d)", p.Position, p.End)
			}
		} else if p.Count > 1 && p.ContentBytes > ItemPageBudgetBytes {
			t.Fatalf("page of %d bytes over budget", p.ContentBytes)
		}
		for i, it := range p.Items {
			if !bytes.Equal(it, items[p.Position+i]) {
				t.Fatalf("item %d differs", p.Position+i)
			}
		}
		next = p.End
	}
	if next != 700 || !sawOversize {
		t.Fatalf("walk ended at %d, oversize seen %v", next, sawOversize)
	}
	last, _ := s.PutItems(PutRequest{Owner: "tab", Kind: "read_page.elements", Limit: 50, FromEnd: true}, items)
	back := walkAll(t, s, last, "tab", "read_page.elements", true)
	end := 700
	for _, p := range back {
		if p.End != end {
			t.Fatalf("backward page [%d,%d) does not end at %d", p.Position, p.End, end)
		}
		end = p.Position
	}
	if end != 0 {
		t.Fatalf("prev_cursor walk stopped at %d", end)
	}
}
