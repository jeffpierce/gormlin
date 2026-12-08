package library_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/library"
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
// the open tabs are saved, closed history fills the room left newest first,
// the closes that don't fit are left out of the file and each is named once.
func TestOversizedClosedTabsBelowCountGuardDontFailTheSave(t *testing.T) {
	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	big := hugeURL(14) // about 84 MiB serialized; three fit the 256 MiB file, four don't
	var closed []seam.BrowserTab
	for i := 0; i < 4; i++ {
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
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tabs) != 2 || got.ActiveID != "o1" {
		t.Fatalf("restored %d open tabs (active %q), want 2 (o1)", len(got.Tabs), got.ActiveID)
	}
	if ids := tabIDs(got.Closed); strings.Join(ids, ",") != "big0,big1,big2,small" {
		t.Fatalf("restored closed %v, want the three newest big closes and the small one", ids)
	}
	out := logs.String()
	const msg = "browser tab left out of saved session by size guard"
	if n := strings.Count(out, msg); n != 1 || !strings.Contains(out, "tab_id=big3 ") {
		t.Fatalf("%d size-guard receipts over two identical saves, want 1 naming big3", n)
	}
	if !strings.Contains(out, "level=WARN msg=\""+msg) || !strings.Contains(out, "list=closed") ||
		!strings.Contains(out, "effect=closed_tab_not_reopenable_after_restart") || strings.Contains(out, "<<<<") ||
		strings.Contains(out, "browser tabs layout save failed") {
		t.Fatalf("receipt fields or a failed save: %.2000q", out)
	}
}

// Dot's probe: two open tabs that fit the file together, no closed history.
// Both are saved; nothing is left out below the real writer limit.
func TestOpenTabsThatFitTheFileAreAllSaved(t *testing.T) {
	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	big := hugeURL(7) // about 42 MiB serialized each
	open := []seam.BrowserTab{{ID: "pinned", URL: big, Pinned: true}, {ID: "active", URL: big}}
	if err := s.SaveSession(context.Background(), library.Snapshot{Tabs: open, ActiveID: "active"}); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatal(err)
	}
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ids := tabIDs(got.Tabs); strings.Join(ids, ",") != "pinned,active" || got.ActiveID != "active" || !got.Tabs[0].Pinned {
		t.Fatalf("restored %v (active %q), want both tabs with the pinned one pinned", ids, got.ActiveID)
	}
	if strings.Contains(logs.String(), "left out of saved session") {
		t.Fatalf("a tab was left out below the file bound: %.1500q", logs.String())
	}
}

// The active tab is kept first under the byte guard, ahead of the strip
// order; the open tabs that fit come next, and small closed tabs still fit.
func TestOversizedOpenTabsKeepTheActiveTab(t *testing.T) {
	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	big := hugeURL(14)
	var open []seam.BrowserTab
	for i := 0; i < 5; i++ {
		open = append(open, seam.BrowserTab{ID: fmt.Sprintf("o%d", i), URL: big, Pinned: i == 0})
	}
	open = append(open, seam.BrowserTab{ID: "plain", URL: "https://plain.example/"})
	closed := closedList(3, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	if err := s.SaveSession(context.Background(), library.Snapshot{Tabs: open, ActiveID: "o4", Closed: closed}); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatalf("session save with oversized open tabs: %v", err)
	}
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ids := tabIDs(got.Tabs); strings.Join(ids, ",") != "o0,o1,o4,plain" || got.ActiveID != "o4" || len(got.Closed) != 3 {
		t.Fatalf("restored open %v (active %q), %d closed; want [o0 o1 o4 plain] (o4), 3", ids, got.ActiveID, len(got.Closed))
	}
	out := logs.String()
	if n := strings.Count(out, "browser tab left out of saved session by size guard"); n != 2 || !strings.Contains(out, "list=open") ||
		!strings.Contains(out, "tab_id=o2 ") || !strings.Contains(out, "tab_id=o3 ") ||
		!strings.Contains(out, "effect=open_tab_not_restored_after_restart") || strings.Contains(out, "tab_id=o4 ") {
		t.Fatalf("%d open receipts: %.1500q", n, out)
	}
}

// Answer references count toward the file: answers whose observed URLs push
// the file past the writer limit no longer fail the whole save. The ones that
// fit are saved, and each one left out is named in a WARN receipt.
func TestAnswersPastTheFileBoundDontFailTheSave(t *testing.T) {
	e := newClosedTabsEnv(t)
	logs := captureLogs(t)
	s, _ := e.startStore(t)
	big := hugeURL(7)
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	open := []seam.BrowserTab{{ID: "tab", URL: big}}
	var answers []seam.BrowserAnswerReference
	for i := 0; i < 6; i++ {
		answers = append(answers, seam.BrowserAnswerReference{ID: fmt.Sprintf("a%d", i), TabID: "tab", ConversationID: "conv",
			RequestID: "req", OperationID: fmt.Sprintf("op%d", i), ObservedURL: big, State: "complete", CreatedAt: at, UpdatedAt: at})
	}
	snap := library.Snapshot{Tabs: open, ActiveID: "tab", Answers: answers, ClosedAnswers: []string{"gone"}}
	if err := s.SaveSession(context.Background(), snap); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushTabs(); err != nil {
		t.Fatalf("session save with oversized answers: %v", err)
	}
	got, err := library.NewStore(e.h, e.p).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, a := range got.Answers {
		ids = append(ids, a.ID)
	}
	if len(got.Tabs) != 1 || strings.Join(ids, ",") != "a0,a1,a2,a3,a4" || len(got.ClosedAnswers) != 1 {
		t.Fatalf("restored %d tabs, answers %v, closes %v; want the tab, a0-a4 and the close", len(got.Tabs), ids, got.ClosedAnswers)
	}
	out := logs.String()
	const msg = "browser answer reference left out of saved session by size guard"
	if n := strings.Count(out, msg); n != 1 || !strings.Contains(out, "level=WARN msg=\""+msg) ||
		!strings.Contains(out, "answer_id=a5 ") || !strings.Contains(out, "effect=answer_reference_not_restored_after_restart") ||
		strings.Contains(out, "<<<<") || strings.Contains(out, "browser tabs layout save failed") {
		t.Fatalf("%d answer receipts: %.1500q", n, out)
	}
}

func tabIDs(tabs []seam.BrowserTab) []string {
	var out []string
	for _, t := range tabs {
		out = append(out, t.ID)
	}
	return out
}
