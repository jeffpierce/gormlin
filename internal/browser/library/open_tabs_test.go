package library_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/layoutfile"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func openList(n int) []seam.BrowserTab {
	out := make([]seam.BrowserTab, 0, n)
	for i := 0; i < n; i++ { // strip order: o0 is leftmost
		out = append(out, seam.BrowserTab{ID: fmt.Sprintf("o%d", i), URL: fmt.Sprintf("https://open.example/%d?token=secret", i),
			Title: "open", Pinned: i < 2})
	}
	return out
}

// More open tabs than the old 200-tab bound are all saved and restored; the
// save is not refused, and nothing under the runaway guard is logged as left out.
func TestOpenTabsPastOldBoundAreAllSaved(t *testing.T) {
	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	open := openList(250)
	if err := s.SaveSession(context.Background(), library.Snapshot{Tabs: open, ActiveID: "o249", Closed: closedList(3, time.Now().UTC())}); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatalf("save of 250 open tabs: %v", err)
	}
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tabs) != 250 || got.Tabs[249].ID != "o249" || got.ActiveID != "o249" || len(got.Closed) != 3 {
		t.Fatalf("restored %d open (active %q), %d closed; want 250 (o249), 3", len(got.Tabs), got.ActiveID, len(got.Closed))
	}
	if strings.Contains(logs.String(), "runaway guard") {
		t.Fatalf("a tab was logged as left out under the guard: %q", logs.String())
	}
}

// A saved file already holding more open tabs than the old bound loads whole,
// instead of failing the session load.
func TestSavedFilePastOldOpenBoundStillLoads(t *testing.T) {
	e := newClosedTabsEnv(t)
	var b strings.Builder
	b.WriteString(`{"version":1,"width":900,"height":700,"active_tab_id":"o0","tabs":[`)
	for i := 0; i < 201; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"id":"o%d","url":"https://open.example/%d","title":"O"}`, i, i)
	}
	b.WriteString(`],"closed_tabs":[{"id":"c0","url":"https://closed.example/","title":"C"}]}`)
	if err := os.WriteFile(e.layoutPath(), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if len(snap.Tabs) != 201 || len(snap.Closed) != 1 || snap.ActiveID != "o0" {
		t.Fatalf("loaded %d open, %d closed, active %q; want 201, 1, o0", len(snap.Tabs), len(snap.Closed), snap.ActiveID)
	}
}

// Past the runaway guard the strip's rightmost tabs are left out of the saved
// session, but the active tab is always kept. Each tab left out is named once
// in a WARN receipt with its URL redacted; a caller that keeps resending the
// same strip is not re-paged, and a tab is named again only after it was
// saved in between.
func TestOpenTabRunawayGuardAtQueueNamesEachTabOnce(t *testing.T) {
	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	open := openList(library.MaxOpenTabs + 2)
	active := open[len(open)-1].ID // past the guard: it takes the last kept slot
	for i := 0; i < 2; i++ {
		if err := s.SaveSession(context.Background(), library.Snapshot{Tabs: open, ActiveID: active}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatal(err)
	}
	out := logs.String()
	const msg = "browser open tab left out of saved session by runaway guard"
	if n := strings.Count(out, msg); n != 2 {
		t.Fatalf("%d receipts, want 2: %q", n, out)
	}
	for _, id := range []string{fmt.Sprintf("o%d", library.MaxOpenTabs-1), fmt.Sprintf("o%d", library.MaxOpenTabs)} {
		if !strings.Contains(out, "tab_id="+id+" ") {
			t.Fatalf("no receipt names %s: %q", id, out)
		}
	}
	if strings.Contains(out, "tab_id="+active+" ") {
		t.Fatalf("the active tab was left out: %q", out)
	}
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "where=session_queue") ||
		!strings.Contains(out, "effect=open_tab_not_restored_after_restart") || strings.Contains(out, "secret") {
		t.Fatalf("receipt fields: %q", out)
	}
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tabs) != library.MaxOpenTabs || got.Tabs[0].ID != "o0" || got.Tabs[len(got.Tabs)-1].ID != active || got.ActiveID != active {
		t.Fatalf("saved %d open tabs (first %q, last %q, active %q)", len(got.Tabs), got.Tabs[0].ID, got.Tabs[len(got.Tabs)-1].ID, got.ActiveID)
	}

	// The strip shrinks under the guard, then grows past it again: the
	// re-dropped tab is named again, because it was saved in between.
	if err := s.SaveSession(context.Background(), library.Snapshot{Tabs: open[:library.MaxOpenTabs], ActiveID: "o0"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSession(context.Background(), library.Snapshot{Tabs: open[:library.MaxOpenTabs+1], ActiveID: "o0"}); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(logs.String(), msg); n != 3 {
		t.Fatalf("%d receipts after the strip regrew, want 3", n)
	}
}

// A saved file past the runaway guard restores its first tabs (keeping the
// active one) and names each tab it does not restore at startup.
func TestOpenTabRunawayGuardAtLoadNamesEachTab(t *testing.T) {
	e := newClosedTabsEnv(t)
	var b strings.Builder
	b.WriteString(`{"version":1,"active_tab_id":"o3","tabs":[`)
	for i := 0; i < library.MaxOpenTabs+1; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"id":"o%d","url":"https://open.example/%d","title":"O"}`, i, i)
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
	if len(snap.Tabs) != library.MaxOpenTabs || snap.ActiveID != "o3" {
		t.Fatalf("loaded %d open tabs (active %q), want %d", len(snap.Tabs), snap.ActiveID, library.MaxOpenTabs)
	}
	out := logs.String()
	if strings.Count(out, "browser open tab left out of saved session by runaway guard") != 1 ||
		!strings.Contains(out, fmt.Sprintf("tab_id=o%d ", library.MaxOpenTabs)) || !strings.Contains(out, "where=startup_load") ||
		!strings.Contains(out, "effect=saved_open_tab_not_restored") {
		t.Fatalf("load receipt: %q", out)
	}
	// The browser has trimmed its own copy but its repair save hasn't landed:
	// a geometry-only write (internal/shell's saveLocked) still succeeds and
	// leaves the on-disk list for that save to replace.
	file, err := layoutfile.Open(e.layoutPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Update(func(l *layoutfile.Layout) { l.X, l.Y, l.Width, l.Height = 10, 20, 1280, 800 }); err != nil {
		t.Fatalf("geometry write during startup repair: %v", err)
	}
	if l, _, err := file.Read(); err != nil || l.Width != 1280 || len(l.Tabs) != library.MaxOpenTabs+1 {
		t.Fatalf("after geometry write: err=%v width=%d tabs=%d", err, l.Width, len(l.Tabs))
	}
	// One ERROR carries the count; each tab still gets its own INFO receipt.
	if strings.Count(out, "level=ERROR") != 1 || !strings.Contains(out, "open_tabs_not_restored=1 ") ||
		strings.Contains(out, "level=WARN") || !strings.Contains(out, "level=INFO msg=\"browser open tab left out") {
		t.Fatalf("startup levels: %q", out)
	}
}

func TestGuardOpenTabsKeepsActiveAndCopies(t *testing.T) {
	in := openList(library.MaxOpenTabs + 3)
	kept, dropped := library.GuardOpenTabs(in, "o1")
	if len(kept) != library.MaxOpenTabs || len(dropped) != 3 || dropped[0].ID != fmt.Sprintf("o%d", library.MaxOpenTabs) {
		t.Fatalf("active inside the guard: kept %d dropped %d (first %q)", len(kept), len(dropped), dropped[0].ID)
	}
	activeID := in[library.MaxOpenTabs+1].ID
	kept, dropped = library.GuardOpenTabs(in, activeID)
	if len(kept) != library.MaxOpenTabs || kept[len(kept)-1].ID != activeID || len(dropped) != 3 {
		t.Fatalf("active past the guard: kept %d (last %q) dropped %d", len(kept), kept[len(kept)-1].ID, len(dropped))
	}
	for i, want := range []int{library.MaxOpenTabs - 1, library.MaxOpenTabs, library.MaxOpenTabs + 2} {
		if dropped[i].ID != fmt.Sprintf("o%d", want) {
			t.Fatalf("dropped[%d] = %q, want o%d", i, dropped[i].ID, want)
		}
	}
	kept = append(kept, seam.BrowserTab{ID: "x"})
	kept[0].ID = "changed"
	if in[0].ID != "o0" || in[library.MaxOpenTabs].ID != fmt.Sprintf("o%d", library.MaxOpenTabs) {
		t.Fatal("writing the kept result changed the input")
	}
	under := openList(2)
	if k, d := library.GuardOpenTabs(under, ""); len(k) != 2 || d != nil {
		t.Fatalf("under the guard: kept %d dropped %v", len(k), d)
	}
}
