package library_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// hugeURL is a data: URL whose JSON is about six times its length, because
// encoding/json escapes '<' as <. mib MiB of input serializes to about
// 6*mib MiB.
func hugeURL(mib int) string {
	return "data:text/html," + strings.Repeat("<", mib<<20)
}

// Two closes of the same retained tab share its ID. When the count backstop
// drops both, each close is named: the receipts are keyed by the close, not
// the tab ID. Resending the same list names neither again.
func TestClosedTabGuardNamesTwoClosesSharingOneTabID(t *testing.T) {
	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	at := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	closed := closedList(library.MaxClosedTabs, at)
	closed = append(closed,
		seam.BrowserTab{ID: "dup", URL: "https://first.example/", ClosedAt: at.Add(-2 * time.Hour), CloseCause: "operator_close"},
		seam.BrowserTab{ID: "dup", URL: "https://second.example/", ClosedAt: at.Add(-3 * time.Hour), CloseCause: "operator_close"})
	for i := 0; i < 2; i++ {
		if err := s.SaveSession(context.Background(), library.Snapshot{Closed: closed}); err != nil {
			t.Fatal(err)
		}
	}
	out := logs.String()
	if n := strings.Count(out, "browser closed tab dropped by runaway guard"); n != 2 {
		t.Fatalf("%d drop receipts for two closes sharing one tab ID, want 2: %q", n, out)
	}
	if !strings.Contains(out, "url=https://first.example/") || !strings.Contains(out, "url=https://second.example/") {
		t.Fatalf("both closes must be named: %q", out)
	}
}

// Tab data large enough to push window-layout.json past the file bound, with
// both lists far under their count guards, no longer fails the whole save:
// the open tabs are saved, the closes that don't fit are left out of the file
// and each is named, and the file stays far enough under the bound that the
// window geometry, which shares it, always has room.
func TestOversizedClosedTabsBelowCountGuardDontFailTheSave(t *testing.T) {
	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	big := hugeURL(9) // about 54 MiB serialized; five of them pass the 256 MiB file bound
	var closed []seam.BrowserTab
	for i := 0; i < 5; i++ {
		closed = append(closed, seam.BrowserTab{ID: fmt.Sprintf("big%d", i), URL: big, Title: "big",
			ClosedAt: at.Add(-time.Duration(i) * time.Minute), CloseCause: "operator_close"})
	}
	closed = append(closed, seam.BrowserTab{ID: "small", URL: "https://small.example/", ClosedAt: at.Add(-time.Hour), CloseCause: "agent_request"})
	open := []seam.BrowserTab{{ID: "o0", URL: "https://a.example/"}, {ID: "o1", URL: "https://b.example/"}}
	for i := 0; i < 2; i++ {
		if err := s.SaveSession(context.Background(), library.Snapshot{Tabs: open, ActiveID: "o1", Closed: closed}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatalf("session save with oversized closed tabs: %v", err)
	}
	info, err := os.Stat(e.layoutPath())
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > int64(filestore.MaxFileBytes/2) {
		t.Fatalf("layout file is %d bytes; the size guard should keep it near a quarter of %d", info.Size(), filestore.MaxFileBytes)
	}
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tabs) != 2 || got.ActiveID != "o1" {
		t.Fatalf("restored %d open tabs (active %q), want 2 (o1)", len(got.Tabs), got.ActiveID)
	}
	ids := map[string]bool{}
	for _, c := range got.Closed {
		ids[c.ID] = true
	}
	if !ids["big0"] || !ids["small"] || len(got.Closed) != 2 {
		t.Fatalf("restored closed %v, want the newest big close and the small one", ids)
	}
	out := logs.String()
	const msg = "browser tab left out of saved session by size guard"
	if n := strings.Count(out, msg); n != 4 {
		t.Fatalf("%d size-guard receipts over two identical saves, want 4 (each omitted close once)", n)
	}
	for i := 1; i < 5; i++ {
		if !strings.Contains(out, fmt.Sprintf("tab_id=big%d ", i)) {
			t.Fatalf("big%d not named", i)
		}
	}
	if !strings.Contains(out, "level=WARN msg=\""+msg) || !strings.Contains(out, "list=closed") ||
		!strings.Contains(out, "effect=closed_tab_not_reopenable_after_restart") || strings.Contains(out, "<<<<") ||
		strings.Contains(out, "browser tabs layout save failed") {
		t.Fatalf("receipt fields or a failed save: %.2000q", out)
	}
}

// Oversized open tabs: the active tab is kept first, the other open tabs that
// don't fit are named, and the small closed tabs still fit after them.
func TestOversizedOpenTabsKeepTheActiveTab(t *testing.T) {
	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	big := hugeURL(9)
	var open []seam.BrowserTab
	for i := 0; i < 5; i++ {
		open = append(open, seam.BrowserTab{ID: fmt.Sprintf("o%d", i), URL: big, Pinned: i == 0})
	}
	open = append(open, seam.BrowserTab{ID: "plain", URL: "https://plain.example/"})
	closed := closedList(3, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	if err := s.SaveSession(context.Background(), library.Snapshot{Tabs: open, ActiveID: "o3", Closed: closed}); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatalf("session save with oversized open tabs: %v", err)
	}
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tabs) != 2 || got.Tabs[0].ID != "o3" || got.Tabs[1].ID != "plain" || got.ActiveID != "o3" || len(got.Closed) != 3 {
		t.Fatalf("restored open %v (active %q), %d closed; want [o3 plain] (o3), 3", tabIDs(got.Tabs), got.ActiveID, len(got.Closed))
	}
	out := logs.String()
	if n := strings.Count(out, "browser tab left out of saved session by size guard"); n != 4 || !strings.Contains(out, "list=open") ||
		!strings.Contains(out, "effect=open_tab_not_restored_after_restart") || strings.Contains(out, "tab_id=o3 ") {
		t.Fatalf("%d open receipts: %.1500q", n, out)
	}
}

func tabIDs(tabs []seam.BrowserTab) []string {
	var out []string
	for _, t := range tabs {
		out = append(out, t.ID)
	}
	return out
}
