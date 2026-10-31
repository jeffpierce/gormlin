package layoutfile

import (
	"path/filepath"
	"testing"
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
