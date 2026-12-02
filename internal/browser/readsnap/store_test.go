package readsnap

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func refusal(t *testing.T, err error, code, reason string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code || e.Reason != reason {
		t.Fatalf("got %v, want %s/%s", err, code, reason)
	}
}

func put(t *testing.T, s *Store, owner, text string) Page {
	t.Helper()
	p, err := s.PutText(PutRequest{Owner: owner, Kind: "read_page.text", Limit: 4}, text)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func next(s *Store, owner string, p Page) error {
	_, err := s.Page(PageRequest{Owner: owner, Kind: "read_page.text", Cursor: p.NextCursor})
	return err
}

func TestCursorRefusalsAreTyped(t *testing.T) {
	s, _ := testStore(Options{})
	p := put(t, s, "tab1", "0123456789")
	parts := strings.Split(p.NextCursor, ".")
	body, _ := base64.RawURLEncoding.DecodeString(parts[1])
	forgedBody := strings.Replace(string(body), `"p":4`, `"p":8`, 1)
	forged := parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(forgedBody)) + "." + parts[2]
	other, _ := testStore(Options{})
	foreign := put(t, other, "tab1", "0123456789").NextCursor
	cases := []struct{ owner, kind, cursor, reason string }{
		{"tab1", "read_page.text", "garbage", InvalidMalformed},
		{"tab1", "read_page.text", "rs1.!!.!!", InvalidMalformed},
		{"tab1", "read_page.text", "rs2." + parts[1] + "." + parts[2], InvalidVersion},
		{"tab1", "read_page.text", forged, InvalidSignature},
		{"tab1", "read_page.text", foreign, InvalidForeignStore},
		{"tab2", "read_page.text", p.NextCursor, InvalidWrongOwner},
		{"tab1", "read_page.elements", p.NextCursor, InvalidWrongKind},
	}
	for _, c := range cases {
		_, err := s.Page(PageRequest{Owner: c.owner, Kind: c.kind, Cursor: c.cursor})
		refusal(t, err, CodeCursorInvalid, c.reason)
	}
	if err := next(s, "tab1", p); err != nil {
		t.Fatalf("genuine cursor refused: %v", err)
	}
}

func TestStaleReasonsAreTruthful(t *testing.T) {
	clk := newClock()
	s, _ := testStore(Options{Now: clk.Now, MaxPerOwner: 2, Tombstones: 8})
	nav, closed := put(t, s, "a", "0123456789"), put(t, s, "b", "0123456789")
	s.Invalidate("a", ReasonNavigated)
	s.Invalidate("b", ReasonClosed)
	refusal(t, next(s, "a", nav), CodeCursorStale, string(ReasonNavigated))
	refusal(t, next(s, "b", closed), CodeCursorStale, string(ReasonClosed))

	idle := put(t, s, "c", "0123456789")
	clk.Add(DefaultIdleTTL - time.Second)
	if err := next(s, "c", idle); err != nil {
		t.Fatalf("touched before TTL: %v", err)
	}
	clk.Add(DefaultIdleTTL - time.Second) // idle TTL counts from the last use
	if err := next(s, "c", idle); err != nil {
		t.Fatalf("refused inside idle TTL after a touch: %v", err)
	}
	clk.Add(DefaultIdleTTL)
	refusal(t, next(s, "c", idle), CodeCursorStale, string(ReasonExpired))

	first := put(t, s, "d", "0123456789")
	put(t, s, "d", "0123456789")
	put(t, s, "d", "0123456789") // third for owner d: first goes
	refusal(t, next(s, "d", first), CodeCursorStale, string(ReasonEvicted))

	for i := 0; i < 10; i++ { // push first's tombstone out of the 8-entry ring
		s.Invalidate("d", ReasonClosed)
		put(t, s, "d", "x")
	}
	refusal(t, next(s, "d", first), CodeCursorStale, string(ReasonUnknown))
}

// Store total: least recently used goes first, a touched snapshot survives,
// and sustained pressure WARNs once per streak, not per eviction.
func TestStoreLRUAndPressureWarnOncePerStreak(t *testing.T) {
	clk := newClock()
	text := strings.Repeat("z", 1000)
	cost := int64(1000 + entryOverhead + len("o0") + len("read_page.text"))
	s, logs := testStore(Options{Now: clk.Now, MaxStoreBytes: 3 * cost})
	a, b := put(t, s, "o0", text), put(t, s, "o1", text)
	put(t, s, "o2", text)
	if err := next(s, "o0", a); err != nil { // touch a: b is now the LRU
		t.Fatal(err)
	}
	put(t, s, "o3", text)
	refusal(t, next(s, "o1", b), CodeCursorStale, string(ReasonEvicted))
	if err := next(s, "o0", a); err != nil {
		t.Fatalf("recently used snapshot evicted: %v", err)
	}
	for i := 4; i < 12; i++ {
		put(t, s, fmt.Sprintf("o%d", i), text)
	}
	if n := strings.Count(logs.String(), `"level":"WARN"`); n != 1 {
		t.Fatalf("%d pressure WARNs over one streak, want 1", n)
	}
	s.Invalidate("o11", ReasonClosed)
	put(t, s, "o12", text) // fits: streak ends
	for i := 13; i < 16; i++ {
		put(t, s, fmt.Sprintf("o%d", i), text)
	}
	if n := strings.Count(logs.String(), `"level":"WARN"`); n != 2 {
		t.Fatalf("%d pressure WARNs over two streaks, want 2", n)
	}
}

func TestSizeLimitRefusedWithMeasureAndNoPageTextInLogs(t *testing.T) {
	s, logs := testStore(Options{MaxSnapshotBytes: 64})
	_, err := s.PutText(PutRequest{Owner: "tab", Kind: "k", Meta: Meta{Selector: "#x"}}, strings.Repeat("q", 65))
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeSizeLimit || e.MeasuredBytes != 65 || e.CapBytes != 64 {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(logs.String(), `"level":"WARN"`) {
		t.Fatal("size_limit refusal not logged at WARN")
	}
	p := put(t, s, "tab", "SECRETBODY")
	_ = next(s, "tab", p)
	if strings.Contains(logs.String(), "SECRET") {
		t.Fatal("page text reached the log")
	}
}

func TestParallelPutPageInvalidate(t *testing.T) {
	s, _ := testStore(Options{MaxStoreBytes: 64 << 10})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			owner := fmt.Sprintf("tab%d", g%3)
			for i := 0; i < 200; i++ {
				p, err := s.PutText(PutRequest{Owner: owner, Kind: "k", Limit: 7}, strings.Repeat("ab😀", 50+i))
				if err != nil {
					t.Error(err)
					return
				}
				for c := p.NextCursor; c != ""; {
					q, err := s.Page(PageRequest{Owner: owner, Kind: "k", Cursor: c})
					if err != nil {
						if CodeOf(err) != CodeCursorStale {
							t.Error(err)
						}
						break
					}
					c = q.NextCursor
				}
				if i%17 == 0 {
					s.Invalidate(owner, ReasonNavigated)
				}
			}
		}(g)
	}
	wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	var sum int64
	for _, e := range s.byID {
		sum += e.cost
	}
	if sum != s.total || int64(len(s.byID)) != int64(s.lru.Len()) || s.total > 64<<10 {
		t.Fatalf("accounting drifted: sum %d total %d entries %d lru %d", sum, s.total, len(s.byID), s.lru.Len())
	}
}
