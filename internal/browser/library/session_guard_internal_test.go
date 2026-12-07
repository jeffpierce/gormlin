package library

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/layoutfile"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// entryBytes never undercounts what an entry adds to the indented file, for
// strings encoding/json escapes, invalid UTF-8, U+2028/U+2029 and plain text.
func TestEntryBytesBoundsTheIndentedEntry(t *testing.T) {
	odd := []string{"", "plain https://a.example/x?y=1", "<&>\"\\\x00\x1f", "   line seps", "\xff\xfe broken",
		"日本語のタイトル", strings.Repeat("<", 1000), strings.Repeat("\xe2", 50)}
	for _, s := range odd {
		tab := seam.BrowserTab{ID: s, URL: s, Title: s, Pinned: true, RestoreBasis: "last_get",
			ClosedAt: time.Date(2026, 12, 7, 1, 2, 3, 456789, time.UTC), CloseCause: s}
		for _, l := range []layoutfile.Layout{
			{Version: 1, Tabs: []layoutfile.Tab{{ID: s, URL: s, Title: s, Pinned: true, RestoreBasis: "last_get"}}},
			{Version: 1, ClosedTabs: closedToLayout([]seam.BrowserTab{tab})},
		} {
			with, err := json.MarshalIndent(l, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			without, _ := json.MarshalIndent(layoutfile.Layout{Version: 1}, "", "  ")
			if added, bound := len(with)-len(without), entryBytes(tab); added > bound {
				t.Fatalf("%q: entry adds %d bytes, bound %d", s, added, bound)
			}
		}
	}
}
