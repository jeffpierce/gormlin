package library_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/layoutfile"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// widestFile is window-layout.json for these open tabs with every geometry
// field at its widest (maximized:false is one byte wider than true), the way
// a later geometry-only write could leave it.
func widestFile(t *testing.T, tabs []seam.BrowserTab, activeID string) int {
	t.Helper()
	l := layoutfile.Layout{Version: layoutfile.Version, X: math.MinInt32, Y: math.MinInt32, Width: math.MinInt32,
		Height: math.MinInt32, Maximized: false, ActiveTabID: activeID}
	for _, tab := range tabs {
		l.Tabs = append(l.Tabs, layoutfile.Tab{ID: tab.ID, URL: tab.URL, Title: tab.Title, Pinned: tab.Pinned, RestoreBasis: tab.RestoreBasis})
	}
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return len(data)
}

// Dot's case: 128 pinned tabs whose file, at the widest geometry, is
// 268,428,077 bytes, under the 268,435,456-byte writer limit. The size
// estimate counts high, so it would leave one out; the exact measurement keeps
// all 128 and names none.
func TestOpenTabsThatFitExactlyAreAllSaved(t *testing.T) {
	const n, target = 128, 268_428_077
	mk := func(urlLen int) []seam.BrowserTab {
		url := "https://fit.example/" + strings.Repeat("a", urlLen)
		tabs := make([]seam.BrowserTab, n)
		for i := range tabs {
			tabs[i] = seam.BrowserTab{ID: fmt.Sprintf("tab-%03d", i), URL: url, Pinned: true, RestoreBasis: "current"}
		}
		return tabs
	}
	base := widestFile(t, mk(0), "tab-000")
	tabs := mk((target - base) / n)
	size := widestFile(t, tabs, "tab-000")
	if size > filestore.MaxFileBytes || size < target-n {
		t.Fatalf("fixture is %d bytes at the widest geometry, want about %d (limit %d)", size, target, filestore.MaxFileBytes)
	}

	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	if err := s.SaveSession(context.Background(), library.Snapshot{Tabs: tabs, ActiveID: "tab-000"}); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatalf("save of %d tabs that fit the file (%d bytes at widest geometry): %v", n, size, err)
	}
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tabs) != n || got.ActiveID != "tab-000" {
		t.Fatalf("restored %d of %d tabs that fit the file (%d bytes at widest geometry), active %q: %.600q",
			len(got.Tabs), n, size, got.ActiveID, logs.String())
	}
	out := logs.String()
	if strings.Contains(out, "left out of saved session") {
		t.Fatalf("a tab that fits was named as left out: %.600q", out)
	}
	if !strings.Contains(out, "browser session size guard measured exactly") || !strings.Contains(out, "left_out=0\n") {
		t.Fatalf("no debug line for the exact measurement: %.600q", out)
	}
	// Geometry can still be written at its widest afterwards.
	file, err := layoutfile.Open(e.layoutPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Update(func(l *layoutfile.Layout) {
		l.X, l.Y, l.Width, l.Height, l.Maximized = math.MinInt32, math.MinInt32, math.MinInt32, math.MinInt32, false
	}); err != nil {
		t.Fatalf("widest geometry write after the exact fit: %v", err)
	}
}
