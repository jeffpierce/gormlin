package layoutfile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Geometry and tabs are written by different owners; neither may erase the other.
func TestUpdatesKeepOtherOwnersFields(t *testing.T) {
	f, err := Open(filepath.Join(t.TempDir(), "window-layout.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Update(func(l *Layout) { l.Width, l.Height, l.X = 1200, 800, 10 }); err != nil {
		t.Fatal(err)
	}
	if err := f.Update(func(l *Layout) {
		l.Tabs = []Tab{{ID: "a", URL: "https://a.example"}, {ID: "b", URL: "https://b.example", Pinned: true}}
		l.ActiveTabID = "b"
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.Update(func(l *Layout) { l.Width = 1300 }); err != nil {
		t.Fatal(err)
	}
	got, found, err := f.Read()
	if err != nil || !found {
		t.Fatalf("read: found=%t err=%v", found, err)
	}
	if got.Width != 1300 || got.Height != 800 || len(got.Tabs) != 2 || got.Tabs[1].ID != "b" || got.ActiveTabID != "b" {
		t.Fatalf("layout = %+v", got)
	}
}

// The closed list's runaway guard refuses a write past it (the browser trims
// and names entries first) but never fails a read: a file already past it
// keeps its open tabs and geometry.
func TestClosedTabGuardRefusesWriteNotRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window-layout.json")
	f, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	over := make([]ClosedTab, MaxClosedTabs+1)
	for i := range over {
		over[i] = ClosedTab{Tab: Tab{ID: fmt.Sprintf("c%d", i), URL: "https://c.example/"}}
	}
	if err := f.Update(func(l *Layout) { l.ClosedTabs = over }); err == nil || !strings.Contains(err.Error(), "runaway guard") {
		t.Fatalf("write past the guard: %v", err)
	}
	raw, err := json.Marshal(Layout{Version: Version, Width: 900, Height: 700,
		Tabs: []Tab{{ID: "open", URL: "https://open.example/"}}, ClosedTabs: over})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	got, found, err := f.Read()
	if err != nil || !found || got.Width != 900 || len(got.Tabs) != 1 || len(got.ClosedTabs) != MaxClosedTabs+1 {
		t.Fatalf("read past the guard: found=%t err=%v width=%d tabs=%d closed=%d", found, err, got.Width, len(got.Tabs), len(got.ClosedTabs))
	}
	// A geometry-only write leaves the list as it is on disk (the browser's
	// repair save trims it), so it isn't refused by the guard.
	if err := f.Update(func(l *Layout) { l.Width, l.Height = 1200, 800 }); err != nil {
		t.Fatalf("geometry write while the closed list is past the guard: %v", err)
	}
	got, _, err = f.Read()
	if err != nil || got.Width != 1200 || len(got.ClosedTabs) != MaxClosedTabs+1 || len(got.Tabs) != 1 {
		t.Fatalf("after geometry write: err=%v width=%d closed=%d tabs=%d", err, got.Width, len(got.ClosedTabs), len(got.Tabs))
	}
	// Replacing the list past the guard is still refused.
	if err := f.Update(func(l *Layout) { l.ClosedTabs = append([]ClosedTab(nil), l.ClosedTabs...) }); err == nil {
		t.Fatal("a writer that sets the list past the guard must be refused")
	}
}

// closed_at and close_cause are written when known and left out when not, so
// an entry never claims a close time nobody observed.
func TestClosedTabFieldsOmittedWhenUnknown(t *testing.T) {
	at := time.Date(2026, 12, 7, 13, 41, 0, 0, time.UTC)
	raw, err := json.Marshal([]ClosedTab{
		{Tab: Tab{ID: "known", URL: "https://k.example/"}, ClosedAt: at, CloseCause: "operator_close"},
		{Tab: Tab{ID: "unknown", URL: "https://u.example/"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"id":"known","url":"https://k.example/","title":"","closed_at":"2026-12-07T13:41:00Z","close_cause":"operator_close"},` +
		`{"id":"unknown","url":"https://u.example/","title":""}]`
	if string(raw) != want {
		t.Fatalf("got  %s\nwant %s", raw, want)
	}
}

// The open-tab list is no longer refused at 200: a 201-tab strip saves and
// reads back.
func TestOpenTabsPastOldBoundWriteAndRead(t *testing.T) {
	f, err := Open(filepath.Join(t.TempDir(), "window-layout.json"))
	if err != nil {
		t.Fatal(err)
	}
	tabs := make([]Tab, 201)
	for i := range tabs {
		tabs[i] = Tab{ID: fmt.Sprintf("o%d", i), URL: "https://o.example/"}
	}
	if err := f.Update(func(l *Layout) { l.Tabs = tabs }); err != nil {
		t.Fatalf("write of 201 open tabs: %v", err)
	}
	got, _, err := f.Read()
	if err != nil || len(got.Tabs) != 201 {
		t.Fatalf("read back %d open tabs: %v", len(got.Tabs), err)
	}
}

// The open-tab runaway guard refuses a write past it (the browser names each
// tab it leaves out first) but never fails a read: a file already past it
// keeps its geometry and closed tabs.
func TestOpenTabGuardRefusesWriteNotRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window-layout.json")
	f, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	over := make([]Tab, MaxOpenTabs+1)
	for i := range over {
		over[i] = Tab{ID: fmt.Sprintf("o%d", i), URL: "https://o.example/"}
	}
	if err := f.Update(func(l *Layout) { l.Tabs = over }); err == nil || !strings.Contains(err.Error(), "runaway guard") {
		t.Fatalf("write past the guard: %v", err)
	}
	raw, err := json.Marshal(Layout{Version: Version, Width: 900, Height: 700, Tabs: over,
		ClosedTabs: []ClosedTab{{Tab: Tab{ID: "c0", URL: "https://c.example/"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	got, found, err := f.Read()
	if err != nil || !found || got.Width != 900 || len(got.Tabs) != MaxOpenTabs+1 || len(got.ClosedTabs) != 1 {
		t.Fatalf("read past the guard: found=%t err=%v width=%d tabs=%d closed=%d", found, err, got.Width, len(got.Tabs), len(got.ClosedTabs))
	}
	// Dot's recovery case: a geometry-only write while the browser's repair
	// save is still queued keeps the on-disk lists and is not refused.
	if err := f.Update(func(l *Layout) { l.X, l.Y, l.Maximized = 40, 60, true }); err != nil {
		t.Fatalf("geometry write while the open list is past the guard: %v", err)
	}
	got, _, err = f.Read()
	if err != nil || got.X != 40 || !got.Maximized || len(got.Tabs) != MaxOpenTabs+1 || len(got.ClosedTabs) != 1 {
		t.Fatalf("after geometry write: err=%v x=%d tabs=%d closed=%d", err, got.X, len(got.Tabs), len(got.ClosedTabs))
	}
	if err := f.Update(func(l *Layout) { l.Tabs = append([]Tab(nil), l.Tabs...) }); err == nil {
		t.Fatal("a writer that sets the open list past the guard must be refused")
	}
}
