package library_test

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// commit is one main-frame address commit on a tab: a fresh native navigation
// (a typed URL, a link, each hop of a redirect) or a repeated notification.
type commit struct {
	address string
	fresh   bool
	kind    string
}

// browse drives commits through DecideVisit the way the browser does (one tab,
// the last recorded address carried between commits) and returns the visits
// it would append to history.
func browse(secure, private bool, commits []commit, start time.Time) []seam.BrowserHistoryEntry {
	var visits []seam.BrowserHistoryEntry
	last := ""
	for i, c := range commits {
		d := library.DecideVisit(library.VisitTab{Secure: secure, Private: private, PendingKind: c.kind, FreshNavigation: c.fresh, LastAddress: last}, c.address)
		if !d.Record {
			continue
		}
		visits = append(visits, seam.BrowserHistoryEntry{ID: fmt.Sprintf("v%d-%d", len(visits), i), URL: c.address, Title: "t",
			ObservedAt: start.Add(time.Duration(i) * time.Second)})
		last = c.address
	}
	return visits
}

// A sign-in: the start page, then the identity provider and back through a
// redirect chain, then a reload and a duplicate engine notification.
var signIn = []commit{
	{address: "https://portal.example/home", fresh: true},
	{address: "https://login.example/authorize?client_id=c&state=s", fresh: true},
	{address: "https://login.example/mfa", fresh: true},
	{address: "https://portal.example/callback?code=one-time", fresh: true},
	{address: "https://portal.example/dashboard", fresh: true},
	{address: "https://portal.example/dashboard", fresh: true, kind: "reload"},
	{address: "https://portal.example/dashboard"},
}

func TestSecureTabRecordsNoVisitIncludingSignInRedirects(t *testing.T) {
	for i, c := range signIn {
		d := library.DecideVisit(library.VisitTab{Secure: true, PendingKind: c.kind, FreshNavigation: c.fresh}, c.address)
		if d.Record || d.Reason != "secure_not_recorded" {
			t.Fatalf("commit %d (%s) on a Secure tab: %+v, want no visit and reason secure_not_recorded", i, c.address, d)
		}
	}
	if visits := browse(true, false, signIn, time.Now()); len(visits) != 0 {
		t.Fatalf("a Secure tab recorded %d visits: %+v", len(visits), visits)
	}
}

func TestOrdinaryAndPrivateVisitHistoryUnchanged(t *testing.T) {
	ordinary := browse(false, false, signIn, time.Now())
	var urls []string
	for _, v := range ordinary {
		urls = append(urls, v.URL)
	}
	want := []string{"https://portal.example/home", "https://login.example/authorize?client_id=c&state=s", "https://login.example/mfa",
		"https://portal.example/callback?code=one-time", "https://portal.example/dashboard", "https://portal.example/dashboard"}
	if fmt.Sprint(urls) != fmt.Sprint(want) {
		t.Fatalf("ordinary tab visits changed:\n got %v\nwant %v", urls, want)
	}
	for _, tc := range []struct {
		tab  library.VisitTab
		addr string
		want library.VisitDecision
	}{
		{library.VisitTab{FreshNavigation: true}, "https://a.example/", library.VisitDecision{Record: true, Reason: "unclassified_visit"}},
		{library.VisitTab{FreshNavigation: true, PendingKind: "traversal"}, "https://a.example/", library.VisitDecision{Record: true, Reason: "traversal_visit"}},
		{library.VisitTab{FreshNavigation: true, PendingKind: "reload", LastAddress: "https://a.example/"}, "https://a.example/", library.VisitDecision{Record: true, Reason: "reload_visit"}},
		{library.VisitTab{LastAddress: "https://a.example/"}, "https://a.example/", library.VisitDecision{Reason: "address_duplicate"}},
		{library.VisitTab{FreshNavigation: true}, "about:blank", library.VisitDecision{}},
		{library.VisitTab{FreshNavigation: true}, "", library.VisitDecision{}},
		{library.VisitTab{Private: true, FreshNavigation: true}, "https://a.example/", library.VisitDecision{}},
		{library.VisitTab{Private: true, Secure: true, FreshNavigation: true}, "https://a.example/", library.VisitDecision{}},
	} {
		if got := library.DecideVisit(tc.tab, tc.addr); got != tc.want {
			t.Fatalf("DecideVisit(%+v, %q) = %+v, want %+v", tc.tab, tc.addr, got, tc.want)
		}
	}
	if visits := browse(false, true, signIn, time.Now()); len(visits) != 0 {
		t.Fatalf("a Private tab recorded %d visits", len(visits))
	}
}

// The stored history after a Secure sign-in is exactly what it was before,
// read back from a cold store; the same browsing in an ordinary tab adds its
// visits. Existing entries are kept.
func TestSecureBrowsingLeavesTheHistoryStoreUnchanged(t *testing.T) {
	ctx := context.Background()
	p, err := palace.Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	h, err := homes.Open(t.TempDir(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	s := library.NewStore(h, p)
	start := time.Now().UTC().Truncate(time.Second)
	existing := []seam.BrowserHistoryEntry{{ID: "kept-1", URL: "https://news.example/", Title: "News", ObservedAt: start.Add(-time.Hour)}}
	if err := s.SaveHistory(ctx, existing); err != nil {
		t.Fatal(err)
	}
	before, _, err := library.NewStore(h, p).LoadHistory(ctx)
	if err != nil {
		t.Fatal(err)
	}

	history := append(append([]seam.BrowserHistoryEntry(nil), existing...), browse(true, false, signIn, start)...)
	if err := s.SaveHistory(ctx, history); err != nil {
		t.Fatal(err)
	}
	after, _, err := library.NewStore(h, p).LoadHistory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(after) != fmt.Sprint(before) || len(after) != 1 || after[0].ID != "kept-1" {
		t.Fatalf("a Secure sign-in changed stored history:\nbefore %+v\nafter  %+v", before, after)
	}

	history = append(history, browse(false, false, signIn, start.Add(time.Minute))...)
	if err := s.SaveHistory(ctx, history); err != nil {
		t.Fatal(err)
	}
	ordinary, _, err := library.NewStore(h, p).LoadHistory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ordinary) != 1+6 {
		t.Fatalf("ordinary browsing stored %d entries, want the kept one plus 6 visits", len(ordinary))
	}
}
