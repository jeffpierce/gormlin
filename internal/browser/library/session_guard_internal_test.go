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

// The whole-file bound: a layout at the widest geometry, with every list
// present, never serializes past sessionHeaderBound plus the active ID plus
// the entry bounds, so an image within sessionBudget always fits the file.
func TestSessionBudgetBoundsTheWholeFile(t *testing.T) {
	at := time.Date(2026, 12, 7, 1, 2, 3, 456789, time.FixedZone("x", -7*3600))
	for _, s := range []string{"", "<&>\"\\", "id", strings.Repeat("\u2028", 20), "\xff"} {
		tab := seam.BrowserTab{ID: s, URL: s, Title: s, Pinned: true, RestoreBasis: "last_get", ClosedAt: at, CloseCause: s}
		ans := seam.BrowserAnswerReference{ID: s, TabID: s, ConversationID: s, RequestID: s, OperationID: s, ObservedURL: s,
			State: s, CreatedAt: at, UpdatedAt: at}
		l, _, _ := sessionToLayout([]seam.BrowserTab{tab, tab}, s, []seam.BrowserTab{tab, tab},
			[]seam.BrowserAnswerReference{ans, ans}, map[string]struct{}{s: {}, s + "x": {}})
		l.Version, l.X, l.Y, l.Width, l.Height, l.Maximized = 1, -2147483648, -2147483648, -2147483648, -2147483648, false
		data, err := json.MarshalIndent(l, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, '\n') // the writer's newline, which the reader counts
		bound := sessionHeaderBound + jsonStringBound(s) + 4*entryBytes(tab) + 2*answerEntryBytes(ans) +
			jsonStringBound(s) + jsonStringBound(s+"x") + 2*closeEntryOverhead
		if len(data) > bound {
			t.Fatalf("%q: file is %d bytes, bound %d", s, len(data), bound)
		}
	}
}

// The exact path's arithmetic matches the bytes the writer puts on disk: for
// sessions with every list present or absent, odd strings and the widest
// geometry (maximized:false), the measured size equals len(MarshalIndent) of
// the saved image plus the newline the writer appends.
func TestExactSessionSizeMatchesTheWriter(t *testing.T) {
	at := time.Date(2026, 12, 7, 1, 2, 3, 456789, time.FixedZone("x", -7*3600))
	for _, s := range []string{"x", "<&>\"\\", strings.Repeat(" ", 3), "\xff\xfe", "日本"} {
		tab := seam.BrowserTab{ID: "t" + s, URL: "https://a.example/" + s, Title: s, Pinned: true, RestoreBasis: "last_get", ClosedAt: at, CloseCause: s}
		bare := seam.BrowserTab{ID: "b" + s, URL: "u" + s}
		ans := seam.BrowserAnswerReference{ID: "a" + s, TabID: s, ConversationID: s, RequestID: s, OperationID: s, ObservedURL: s,
			State: s, CreatedAt: at, UpdatedAt: at}
		for _, in := range []sessionParts{
			{open: []seam.BrowserTab{tab, bare}, activeID: tab.ID, closed: []seam.BrowserTab{tab, bare},
				answers: []seam.BrowserAnswerReference{ans}, closes: []string{s, s + "y"}},
			{open: []seam.BrowserTab{bare}},
			{closed: []seam.BrowserTab{tab}, answers: []seam.BrowserAnswerReference{ans}},
			{closes: []string{s}},
			{},
		} {
			_, omitted, m := guardSessionExact(in, 0)
			if len(omitted) != 0 || m == nil {
				t.Fatalf("%q: small session left out %d", s, len(omitted))
			}
			l := layoutfile.Layout{Version: layoutfile.Version, X: -2147483648, Y: -2147483648, Width: -2147483648,
				Height: -2147483648, Maximized: false, ActiveTabID: in.activeID, Tabs: tabsToLayout(in.open),
				ClosedTabs: closedToLayout(in.closed), ClosedAnswers: in.closes}
			for _, a := range in.answers {
				l.Answers = append(l.Answers, answerToLayout(a))
			}
			data, err := json.MarshalIndent(l, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if disk := len(data) + len("\n"); m.exactBytes != disk || m.savedBytes != disk {
				t.Fatalf("%q %+v: measured %d (saved %d), on disk %d", s, in, m.exactBytes, m.savedBytes, disk)
			}
		}
	}
}
