package library_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/layoutfile"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// diskBytes is window-layout.json on disk for these open tabs with every
// geometry field at its widest: the MarshalIndent output plus the newline the
// writer adds after it, which the reader counts against the bound.
func diskBytes(t *testing.T, tabs []seam.BrowserTab, activeID string, maximized bool) int {
	t.Helper()
	l := layoutfile.Layout{Version: layoutfile.Version, X: math.MinInt32, Y: math.MinInt32, Width: math.MinInt32,
		Height: math.MinInt32, Maximized: maximized, ActiveTabID: activeID}
	for _, tab := range tabs {
		l.Tabs = append(l.Tabs, layoutfile.Tab{ID: tab.ID, URL: tab.URL, Title: tab.Title, Pinned: tab.Pinned, RestoreBasis: tab.RestoreBasis})
	}
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return len(data) + len("\n")
}

// edgeTabs is 128 pinned tabs whose file, at the widest geometry
// (maximized:false is one byte wider than true), is exactly want bytes on
// disk. The last tab's URL takes up the slack.
func edgeTabs(t *testing.T, want int) []seam.BrowserTab {
	t.Helper()
	const n = 128
	tabs := make([]seam.BrowserTab, n)
	for i := range tabs {
		tabs[i] = seam.BrowserTab{ID: fmt.Sprintf("tab-%03d", i), URL: "https://edge.example/", Pinned: true, RestoreBasis: "current"}
	}
	per := (want - diskBytes(t, tabs, "tab-000", false)) / n
	url := "https://edge.example/" + strings.Repeat("a", per)
	for i := range tabs {
		tabs[i].URL = url
	}
	tabs[n-1].URL += strings.Repeat("b", want-diskBytes(t, tabs, "tab-000", false))
	if got := diskBytes(t, tabs, "tab-000", false); got != want {
		t.Fatalf("fixture is %d bytes on disk, want %d", got, want)
	}
	if diskBytes(t, tabs, "tab-000", true) != want-1 {
		t.Fatal("maximized:false is no longer one byte wider than true")
	}
	return tabs
}

// Dot's repro, at the real bound: the guard must leave room for the widest
// geometry (maximized:false) and for the newline the writer appends after its
// limit check, since the reader counts it. A session whose widest file is
// exactly filestore.MaxFileBytes is kept whole and reads back at every
// geometry; one byte more and the last tab is left out with a receipt, so
// the file still reads back. Two bytes over is Dot's case: the writer
// refused the maximized:false layout and wrote a maximized:true file it
// couldn't read back.
func TestSessionAtTheWriterBoundReadsBack(t *testing.T) {
	for _, tc := range []struct {
		name    string
		disk    int
		keptTab int
	}{
		{"exactly the bound is kept whole", filestore.MaxFileBytes, 128},
		{"one byte over leaves the last tab out", filestore.MaxFileBytes + 1, 127},
		{"two bytes over leaves the last tab out", filestore.MaxFileBytes + 2, 127},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tabs := edgeTabs(t, tc.disk)
			e := newClosedTabsEnv(t)
			logs := captureLogs(t)
			s, _ := e.startStore(t)
			if err := s.SaveSession(context.Background(), library.Snapshot{Tabs: tabs, ActiveID: "tab-000"}); err != nil {
				t.Fatal(err)
			}
			if err := s.FlushTabs(); err != nil {
				t.Fatalf("session save: %v", err)
			}
			file, err := layoutfile.Open(e.layoutPath())
			if err != nil {
				t.Fatal(err)
			}
			for _, maximized := range []bool{false, true} {
				if err := file.Update(func(l *layoutfile.Layout) {
					l.X, l.Y, l.Width, l.Height, l.Maximized = math.MinInt32, math.MinInt32, math.MinInt32, math.MinInt32, maximized
				}); err != nil {
					t.Fatalf("widest geometry write, maximized=%v: %v", maximized, err)
				}
				got, err := library.NewStore(e.h, e.p).Load(context.Background())
				if err != nil {
					t.Fatalf("read back after widest geometry write, maximized=%v: %v", maximized, err)
				}
				if len(got.Tabs) != tc.keptTab || got.ActiveID != "tab-000" {
					t.Fatalf("maximized=%v: restored %d tabs, active %q; want %d and tab-000", maximized, len(got.Tabs), got.ActiveID, tc.keptTab)
				}
			}
			out := logs.String()
			const msg = "browser tab left out of saved session by size guard"
			want := 128 - tc.keptTab
			if n := strings.Count(out, msg); n != want || (want == 1 && !strings.Contains(out, "tab_id=tab-127 ")) {
				t.Fatalf("%d size receipts, want %d naming tab-127: %.800q", n, want, out)
			}
		})
	}
}

// Dot's second repro: a small session with an entry that can't be serialized
// (a year-10000 time) used to fail the whole write, because the fast path
// skipped the check the exact path makes. Now that entry alone is left out,
// with a receipt that names why, and the rest is saved.
func TestUnserializableEntryIsLeftOutNotTheSave(t *testing.T) {
	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	ok := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	bad := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	snap := library.Snapshot{
		Tabs:     []seam.BrowserTab{{ID: "t1", URL: "https://a.example/", Title: "A"}},
		ActiveID: "t1",
		Closed: []seam.BrowserTab{
			{ID: "c-bad", URL: "https://bad.example/", ClosedAt: bad, CloseCause: "user"},
			{ID: "c-ok", URL: "https://ok.example/", ClosedAt: ok, CloseCause: "user"},
		},
		Answers: []seam.BrowserAnswerReference{
			{ID: "a-bad", TabID: "t1", ConversationID: "conv", RequestID: "r", OperationID: "op1", ObservedURL: "https://a.example/", State: "complete", CreatedAt: ok, UpdatedAt: bad},
			{ID: "a-ok", TabID: "t1", ConversationID: "conv", RequestID: "r", OperationID: "op2", ObservedURL: "https://a.example/", State: "complete", CreatedAt: ok, UpdatedAt: ok},
		},
	}
	if err := s.SaveSession(context.Background(), snap); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatalf("one unserializable entry failed the whole save: %v", err)
	}
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tabs) != 1 || got.ActiveID != "t1" || len(got.Closed) != 1 || got.Closed[0].ID != "c-ok" ||
		len(got.Answers) != 1 || got.Answers[0].ID != "a-ok" {
		t.Fatalf("restored tabs %v active %q closed %v answers %d; want t1, c-ok and a-ok", tabIDs(got.Tabs), got.ActiveID, tabIDs(got.Closed), len(got.Answers))
	}
	out := logs.String()
	for _, want := range []string{
		`level=WARN msg="browser tab left out of saved session: entry can't be serialized"`,
		"tab_id=c-bad ", "list=closed ",
		`level=WARN msg="browser answer reference left out of saved session: entry can't be serialized"`,
		"answer_id=a-bad ",
		"year outside of range",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %.1500q", want, out)
		}
	}
	if strings.Contains(out, "by size guard") || strings.Contains(out, "browser tabs layout save failed") {
		t.Fatalf("wrong cause or a failed save: %.1500q", out)
	}
}
