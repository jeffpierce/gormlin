package library_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type closedTabsEnv struct {
	h *homes.Homes
	p *palace.Store
}

func newClosedTabsEnv(t *testing.T) closedTabsEnv {
	t.Helper()
	ctx := context.Background()
	p, err := palace.Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	h, err := homes.Open(t.TempDir(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	return closedTabsEnv{h: h, p: p}
}

func (e closedTabsEnv) layoutPath() string {
	return filepath.Join(e.h.Files.Root(), "window-layout.json")
}

// startStore loads a Store and turns persistence on, as startup does.
func (e closedTabsEnv) startStore(t *testing.T) (*library.Store, library.Snapshot) {
	t.Helper()
	s := library.NewStore(e.h, e.p)
	snap, err := s.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s.BeginTabPersistence()
	return s, snap
}

func closedList(n int, at time.Time) []seam.BrowserTab {
	out := make([]seam.BrowserTab, 0, n)
	for i := 0; i < n; i++ { // newest first: c0 is the newest
		out = append(out, seam.BrowserTab{ID: fmt.Sprintf("c%d", i), URL: fmt.Sprintf("https://closed.example/%d?token=secret", i),
			Title: "closed", ClosedAt: at.Add(-time.Duration(i) * time.Second), CloseCause: "operator_close"})
	}
	return out
}

// captureLogs routes slog.Default into a buffer for the test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// Each closed tab keeps when it closed and who closed it in
// window-layout.json, and a restart reads both back.
func TestClosedTabTimeAndCauseSurviveRestart(t *testing.T) {
	e := newClosedTabsEnv(t)
	s, _ := e.startStore(t)
	at := time.Date(2026, 12, 7, 13, 41, 0, 0, time.UTC)
	closed := []seam.BrowserTab{
		{ID: "a", URL: "https://a.example/", Title: "A", ClosedAt: at, CloseCause: "agent_request"},
		{ID: "b", URL: "https://b.example/", Title: "B", ClosedAt: at.Add(-time.Minute), CloseCause: "unrequested_native_close"},
	}
	if err := s.SaveSession(context.Background(), library.Snapshot{Closed: closed}); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(e.layoutPath())
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		ClosedTabs []map[string]any `json:"closed_tabs"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.ClosedTabs) != 2 || file.ClosedTabs[0]["closed_at"] != "2026-12-07T13:41:00Z" ||
		file.ClosedTabs[0]["close_cause"] != "agent_request" || file.ClosedTabs[1]["close_cause"] != "unrequested_native_close" {
		t.Fatalf("saved closed tabs: %s", raw)
	}
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Closed) != 2 || !got.Closed[0].ClosedAt.Equal(at) || got.Closed[0].CloseCause != "agent_request" ||
		!got.Closed[1].ClosedAt.Equal(at.Add(-time.Minute)) || got.Closed[1].CloseCause != "unrequested_native_close" {
		t.Fatalf("restored closed tabs: %+v", got.Closed)
	}
}

// A file written before the close fields still loads; its entries say the
// cause was not recorded and carry no invented close time.
func TestClosedTabsFromOlderFileLoadAsNotRecorded(t *testing.T) {
	e := newClosedTabsEnv(t)
	old := `{"version":1,"width":800,"height":600,"tabs":[{"id":"open","url":"https://open.example/","title":"Open"}],` +
		`"active_tab_id":"open","closed_tabs":[{"id":"old","url":"https://old.example/","title":"Old","restore_basis":"current"}]}`
	if err := os.WriteFile(e.layoutPath(), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	logs := captureLogs(t)
	_, snap := e.startStore(t)
	if len(snap.Tabs) != 1 || len(snap.Closed) != 1 || snap.Closed[0].ID != "old" ||
		snap.Closed[0].CloseCause != library.CloseCauseNotRecorded || !snap.Closed[0].ClosedAt.IsZero() {
		t.Fatalf("older file: %+v", snap)
	}
	if !strings.Contains(logs.String(), "closed_tabs_close_not_recorded=1") {
		t.Fatalf("load receipt does not count unrecorded entries: %q", logs.String())
	}
}

// More closed tabs than the old 200-entry cut are all saved and restored;
// nothing under the runaway guard is dropped, and nothing is logged as dropped.
func TestClosedTabsPastOldCutAreAllKept(t *testing.T) {
	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	closed := closedList(250, time.Now().UTC())
	if err := s.SaveSession(context.Background(), library.Snapshot{Closed: closed}); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatal(err)
	}
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Closed) != 250 || got.Closed[249].ID != "c249" {
		t.Fatalf("restored %d closed tabs, want 250", len(got.Closed))
	}
	if strings.Contains(logs.String(), "runaway guard") {
		t.Fatalf("a drop was logged under the guard: %q", logs.String())
	}
}

// A saved file already holding more closed tabs than the old cut loads whole,
// open tabs included, instead of failing the session load.
func TestSavedFilePastOldClosedCutStillLoads(t *testing.T) {
	e := newClosedTabsEnv(t)
	var b strings.Builder
	b.WriteString(`{"version":1,"tabs":[{"id":"open","url":"https://open.example/","title":"Open"}],"active_tab_id":"open","closed_tabs":[`)
	for i := 0; i < 201; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"id":"c%d","url":"https://closed.example/%d","title":"C"}`, i, i)
	}
	b.WriteString("]}")
	if err := os.WriteFile(e.layoutPath(), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if len(snap.Tabs) != 1 || len(snap.Closed) != 201 {
		t.Fatalf("loaded %d open, %d closed; want 1, 201", len(snap.Tabs), len(snap.Closed))
	}
}

// Past the runaway guard, the oldest entries are dropped and each is named in
// a WARN receipt with its time and cause, its URL redacted. A caller that
// keeps resending the same overflow is not re-paged.
func TestClosedTabRunawayGuardAtQueueNamesEachDropOnce(t *testing.T) {
	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	closed := closedList(library.MaxClosedTabs+2, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	for i := 0; i < 2; i++ {
		if err := s.SaveSession(context.Background(), library.Snapshot{Closed: closed}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatal(err)
	}
	out := logs.String()
	last, prev := fmt.Sprintf("c%d", library.MaxClosedTabs+1), fmt.Sprintf("c%d", library.MaxClosedTabs)
	if n := strings.Count(out, "browser closed tab dropped by runaway guard"); n != 2 {
		t.Fatalf("%d drop receipts, want 2: %q", n, out)
	}
	for _, id := range []string{last, prev} {
		if !strings.Contains(out, "tab_id="+id+" ") {
			t.Fatalf("no receipt names %s: %q", id, out)
		}
	}
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "where=session_queue") ||
		!strings.Contains(out, "close_cause=operator_close") || !strings.Contains(out, "closed_at=2026-12-06T21:") ||
		strings.Contains(out, "secret") {
		t.Fatalf("drop receipt fields: %q", out)
	}
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Closed) != library.MaxClosedTabs || got.Closed[0].ID != "c0" {
		t.Fatalf("saved %d closed tabs (first %q), want the newest %d", len(got.Closed), got.Closed[0].ID, library.MaxClosedTabs)
	}
}

// A saved file past the runaway guard loads its newest entries and names each
// dropped one at startup.
func TestClosedTabRunawayGuardAtLoadNamesEachDrop(t *testing.T) {
	e := newClosedTabsEnv(t)
	var b strings.Builder
	b.WriteString(`{"version":1,"closed_tabs":[`)
	for i := 0; i < library.MaxClosedTabs+1; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"id":"c%d","url":"https://closed.example/%d","title":"C","closed_at":"2026-12-07T00:00:00Z","close_cause":"agent_request"}`, i, i)
	}
	b.WriteString("]}")
	if err := os.WriteFile(e.layoutPath(), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	logs := captureLogs(t)
	snap, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Closed) != library.MaxClosedTabs {
		t.Fatalf("loaded %d closed tabs, want %d", len(snap.Closed), library.MaxClosedTabs)
	}
	out := logs.String()
	if strings.Count(out, "browser closed tab dropped by runaway guard") != 1 ||
		!strings.Contains(out, fmt.Sprintf("tab_id=c%d ", library.MaxClosedTabs)) || !strings.Contains(out, "where=startup_load") {
		t.Fatalf("load drop receipt: %q", out)
	}
	// One ERROR with the count pages once; each tab is named at INFO.
	if strings.Count(out, "level=ERROR") != 1 || !strings.Contains(out, "browser saved session loaded past runaway guard") ||
		!strings.Contains(out, "closed_tabs_not_restored=1 ") || strings.Contains(out, "level=WARN") ||
		!strings.Contains(out, `level=INFO msg="browser closed tab dropped by runaway guard"`) {
		t.Fatalf("load levels: %q", out)
	}
}

func TestGuardClosedTabsKeepsNewestAndCapsCapacity(t *testing.T) {
	in := make([]int, library.MaxClosedTabs+3)
	for i := range in {
		in[i] = i
	}
	kept, dropped := library.GuardClosedTabs(in)
	if len(kept) != library.MaxClosedTabs || len(dropped) != 3 || dropped[0] != library.MaxClosedTabs {
		t.Fatalf("kept %d dropped %v", len(kept), dropped)
	}
	kept = append(kept, -1) // must not overwrite the dropped entries' backing array
	if in[library.MaxClosedTabs] != library.MaxClosedTabs {
		t.Fatal("append to kept wrote into the input")
	}
	under := []int{1, 2}
	if k, d := library.GuardClosedTabs(under); len(k) != 2 || d != nil {
		t.Fatalf("under the guard: kept %v dropped %v", k, d)
	}
}
