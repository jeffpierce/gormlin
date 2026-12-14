package palace

// citation_projection_test.go — Gormlin-native integration coverage for the seam
// itself, replacing the earlier DBManager-scoped citation_rebuild_test.go,
// citation_reconcile_local_test.go, citation_reconcile_cross_test.go and
// dbmanager_citations_test.go, none of which port (they exercise
// DBManager/Engine plumbing this seam does not have). This exercises the real
// path a caller takes: Open a temporary Store, save memories that cite each
// other across catalogued databases, then read through
// seam.PalaceCitationsService exactly as a tool or the Admin surface would —
// proving the resolved/dangling/out-of-scope split, the local and cross
// drift, and the stale-then-rebuild transition against real Generations
// rather than mocks.

import (
	"context"
	"log/slog"
	"strconv"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func citationCreateDatabase(t *testing.T, store *Store, name string) {
	t.Helper()
	store.mu.Lock()
	err := store.createLocked(name, "test database")
	store.mu.Unlock()
	if err != nil {
		t.Fatalf("createLocked(%q): %v", name, err)
	}
}

func citationSaveMemory(t *testing.T, ctx context.Context, store *Store, commandID, database string, id int64, expected, subject, content string) seam.PalaceMemoryReceipt {
	t.Helper()
	receipt, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{
		CommandID: commandID, Database: database, Action: "save", Memory: seam.PalaceMemory{ID: id, MemoryType: "note", Subject: subject, Content: content},
	})
	if err != nil {
		t.Fatalf("MutateMemory(%s:%d): %v", database, id, err)
	}
	return receipt
}

func TestCitationProjectionResolvesDanglingAndOutOfScope(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	citationCreateDatabase(t, store, "handoff")
	citationCreateDatabase(t, store, "vault")

	citationSaveMemory(t, ctx, store, "s1", "prime", 0, "", "root memory", "body")
	citationSaveMemory(t, ctx, store, "s2", "prime", 0, "", "cites prime:1", "body")
	citationSaveMemory(t, ctx, store, "s3", "prime", 0, "", "cites handoff:1", "body")
	citationSaveMemory(t, ctx, store, "s4", "prime", 0, "", "cites vault:9, a database out of this call's scope", "body")
	citationSaveMemory(t, ctx, store, "s5", "handoff", 0, "", "cites prime:1 and dangling prime:999", "body")

	service := NewCitationsService(store, slog.Default())
	scope := []string{"handoff", "prime"} // caller order does not matter; the query sorts it

	stats, err := service.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "stats", Databases: scope})
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.Scope[0] != "handoff" || stats.Scope[1] != "prime" {
		t.Fatalf("scope = %v, want sorted [handoff prime]", stats.Scope)
	}
	if len(stats.Generations) != 2 {
		t.Fatalf("generations = %+v, want one per scoped database", stats.Generations)
	}
	if stats.Freshness != "stamped" {
		t.Fatalf("stats reply = %+v, want stamped freshness", stats)
	}
	want := seam.PalaceCitationsStats{
		Sources: 4, Targets: 4, Postings: 5, CrossDB: 4,
		Dangling: 1, OutOfScope: 1, SelfRefsSkipped: 0, ArchivedSources: 0,
		Quarantined: "not-observed",
	}
	if *stats.Stats != want {
		t.Fatalf("stats = %+v, want %+v", *stats.Stats, want)
	}
	t.Logf("positive control: 4 sources, 5 postings, dangling and out-of-scope each counted once: %+v", *stats.Stats)

	forward, err := service.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "forward", Databases: scope, Database: "prime", MemoryID: 4})
	if err != nil {
		t.Fatalf("forward prime:4: %v", err)
	}
	if len(forward.Forward) != 1 || forward.Forward[0].Target.Database != "vault" || forward.Forward[0].Target.ID != 9 || forward.Forward[0].Resolved {
		t.Fatalf("forward prime:4 = %+v, want one unresolved out-of-scope posting to vault:9", forward.Forward)
	}

	forwardDangling, err := service.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "forward", Databases: scope, Database: "handoff", MemoryID: 1})
	if err != nil {
		t.Fatalf("forward handoff:1: %v", err)
	}
	if len(forwardDangling.Forward) != 2 {
		t.Fatalf("forward handoff:1 = %+v, want two postings (resolved prime:1, dangling prime:999)", forwardDangling.Forward)
	}
	for _, posting := range forwardDangling.Forward {
		wantResolved := posting.Target.ID == 1
		if posting.Resolved != wantResolved {
			t.Fatalf("forward handoff:1 posting %+v resolved = %v, want %v", posting, posting.Resolved, wantResolved)
		}
	}

	backlinks, err := service.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "backlinks", Databases: scope, Database: "prime", MemoryID: 1})
	if err != nil {
		t.Fatalf("backlinks prime:1: %v", err)
	}
	if backlinks.VisibleTotal != 2 || len(backlinks.Backlinks) != 2 {
		t.Fatalf("backlinks prime:1 = %+v, want two sources", backlinks)
	}
	// Sorted by database then ID: "handoff" precedes "prime".
	if backlinks.Backlinks[0].Source.Database != "handoff" || backlinks.Backlinks[1].Source.Database != "prime" {
		t.Fatalf("backlinks prime:1 order = %+v, want handoff before prime", backlinks.Backlinks)
	}
	for _, posting := range backlinks.Backlinks {
		if !posting.Resolved {
			t.Fatalf("backlinks prime:1 posting %+v should be resolved: prime:1 exists", posting)
		}
	}

	stripCitationEdges(t, store) // drift on a Palace written before writes kept citation edges
	drift, err := service.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "drift", Databases: scope})
	if err != nil {
		t.Fatalf("drift: %v", err)
	}
	if len(drift.Drift) != 3 { // "handoff", "prime", and the cross entry ("")
		t.Fatalf("drift entries = %d, want 3 (one per scoped database plus cross)", len(drift.Drift))
	}
	var primeDrift, handoffDrift, crossDrift *seam.PalaceCitationsDrift
	for i := range drift.Drift {
		switch drift.Drift[i].Database {
		case "prime":
			primeDrift = &drift.Drift[i]
		case "handoff":
			handoffDrift = &drift.Drift[i]
		case "":
			crossDrift = &drift.Drift[i]
		}
	}
	if primeDrift == nil || handoffDrift == nil || crossDrift == nil {
		t.Fatalf("drift missing an expected database entry: %+v", drift.Drift)
	}
	if len(primeDrift.Missing) != 1 || primeDrift.Missing[0].Source.ID != 2 || primeDrift.Missing[0].Target.ID != 1 {
		t.Fatalf("prime drift Missing = %+v, want the one desired same-db posting prime:2 -> prime:1 (nothing is stored yet)", primeDrift.Missing)
	}
	if len(primeDrift.Extra) != 0 || primeDrift.Applied || primeDrift.Quarantined != "not-observed" {
		t.Fatalf("prime drift = %+v, want no Extra, Applied false, Quarantined not-observed", primeDrift)
	}
	if len(handoffDrift.Missing) != 0 {
		t.Fatalf("handoff drift Missing = %+v, want none: handoff:1's only resolved ref is cross-database", handoffDrift.Missing)
	}
	if crossDrift.StoredUnavailable || len(crossDrift.Missing) != 2 || len(crossDrift.Extra) != 0 || crossDrift.Applied || crossDrift.Quarantined != "not-observed" {
		t.Fatalf("cross drift = %+v, want both resolved cross postings Missing, no Extra, and no write", *crossDrift)
	}
	gotCross := map[string]bool{}
	for _, posting := range crossDrift.Missing {
		gotCross[posting.Source.Database+":"+strconv.FormatInt(posting.Source.ID, 10)+"->"+posting.Target.Database+":"+strconv.FormatInt(posting.Target.ID, 10)] = true
	}
	if !gotCross["prime:3->handoff:1"] || !gotCross["handoff:1->prime:1"] {
		t.Fatalf("cross drift Missing = %+v, want prime:3 -> handoff:1 and handoff:1 -> prime:1", crossDrift.Missing)
	}
	t.Log("positive control: local and cross drift report real missing postings and remain read-only")
}

func TestCitationProjectionStaleTransitionRebuildsAtNewGeneration(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	r1 := citationSaveMemory(t, ctx, store, "s1", "prime", 0, "", "root memory", "body")
	r2 := citationSaveMemory(t, ctx, store, "s2", "prime", 0, "", "no citation yet", "body")

	service := NewCitationsService(store, slog.Default())
	scope := []string{"prime"}

	before, err := service.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "stats", Databases: scope})
	if err != nil {
		t.Fatal(err)
	}
	if before.Stats.Postings != 0 {
		t.Fatalf("initial stats = %+v, want zero postings before any citation is written", *before.Stats)
	}
	beforeGeneration := before.Generations[0]

	// Edit the memory's text through the Memory Bank's own mutation path so it
	// now cites r1. This is the "edit the citing memory's text" step the
	// contract's witness names.
	citationSaveMemory(t, ctx, store, "s3", "prime", r2.Memory.ID, r2.Memory.UpdatedAt, "now cites prime:1", "body")
	_ = r1

	after, err := service.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "stats", Databases: scope})
	if err != nil {
		t.Fatal(err)
	}
	if after.Stats.Postings != 1 {
		t.Fatalf("stats after edit = %+v, want one posting", *after.Stats)
	}
	afterGeneration := after.Generations[0]
	if afterGeneration.Digest == beforeGeneration.Digest || afterGeneration.Sequence <= beforeGeneration.Sequence {
		t.Fatalf("generation did not advance across the edit: before=%+v after=%+v", beforeGeneration, afterGeneration)
	}
	t.Logf("positive control: stale transition observed — generation %+v became %+v and the rebuild picked up the new citation", beforeGeneration, afterGeneration)
}

func TestCitationServiceRejectsUnqualifiedRequests(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	service := NewCitationsService(store, slog.Default())

	cases := []seam.PalaceCitationsQuery{
		{Action: "stats", Databases: nil},                                                  // empty scope
		{Action: "stats", Databases: []string{"prime", "prime"}},                           // duplicate
		{Action: "forward", Databases: []string{"prime"}, Database: "prime", MemoryID: 0},  // non-positive id
		{Action: "forward", Databases: []string{"prime"}, Database: "absent", MemoryID: 1}, // out of scope for forward
		{Action: "stats", Databases: []string{"prime"}, Limit: 101},                        // over the page bound
		{Action: "nonsense", Databases: []string{"prime"}},                                 // unknown action
	}
	for i, in := range cases {
		if _, err := service.QueryCitations(ctx, in); err == nil {
			t.Fatalf("case %d (%+v) was accepted, want ERR-PROTOCOL-UNQUALIFIED", i, in)
		}
	}
}
