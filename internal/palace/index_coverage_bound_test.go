package palace

// index_coverage_bound_test.go — W-native; no quarry provenance. Targeted
// regression support for ruling 62 (prime, 2026-09-22) and for the finding that
// produced it: docs/claude-code-palace-2d-result-2026-09-22.md, step B blocked
// item 1, "Unbounded map growth in index_coverage.go, newly reachable", cited at
// the old Read's :195-197. This is exactly the "demonstrated expensive failure"
// case CLAUDE.md admits a test for — the projection's retained state is the
// thing the contract's Lifetime section bounds, and the failure is silent.
//
// Named split from index_coverage_test.go, which is near its line bound.

import (
	"context"
	"log/slog"
	"strconv"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestIndexCoverageUncataloguedNamesPublishNoState is the bound. One thousand
// uncatalogued names are read in both freshness modes; every one is refused
// projection_unavailable and NONE of them may leave derived state behind. The
// map size is measured before and after, so the assertion is the retained-state
// count itself and not a proxy for it.
func TestIndexCoverageUncataloguedNamesPublishNoState(t *testing.T) {
	ctx := context.Background()
	source := &fakeIndexCoverageSource{names: []string{"fixture"}, snap: indexCoverageFixture(),
		gen: Generation{Database: "fixture", Sequence: 4, Digest: "d4"}}
	cov := NewIndexCoverage(slog.Default())
	cov.SetPinnedCohort(pinnedFixtureCohort, 11)

	// Build the one catalogued database first, so the test distinguishes "the map
	// never grows" from "the map grows only for a catalogued database".
	if _, err := cov.Read(ctx, source, seam.PalaceIndexCoverageQuery{
		Database: "fixture", Freshness: "current"}); err != nil {
		t.Fatalf("catalogued read: %v", err)
	}
	cov.mu.Lock()
	before := len(cov.states)
	cov.mu.Unlock()
	if before != 1 {
		t.Fatalf("retained state after one catalogued read = %d entries, want 1", before)
	}

	for i := 0; i < 1000; i++ {
		name := "uncatalogued-" + strconv.Itoa(i)
		for _, freshness := range []string{"stamped", "current"} {
			_, err := cov.Read(ctx, source, seam.PalaceIndexCoverageQuery{
				Database: name, Freshness: freshness})
			if err == nil {
				t.Fatalf("%s read of uncatalogued %q was accepted", freshness, name)
			}
			typed, ok := err.(seam.TypedError)
			if !ok || typed.UnderlyingCause.Type != CauseProjectionUnavailable {
				t.Fatalf("%s read of uncatalogued %q refused as %v, want %s",
					freshness, name, err, CauseProjectionUnavailable)
			}
		}
	}

	cov.mu.Lock()
	after := len(cov.states)
	_, catalogued := cov.states["fixture"]
	leaked := make([]string, 0, 4)
	for name := range cov.states {
		if name != "fixture" {
			leaked = append(leaked, name)
			if len(leaked) == cap(leaked) {
				break
			}
		}
	}
	cov.mu.Unlock()

	if after != before {
		t.Fatalf("retained state grew from %d to %d entries over 2000 refused reads; first leaked names: %v",
			before, after, leaked)
	}
	if !catalogued {
		t.Fatal("the catalogued database's built state was dropped by a refusal for an unrelated name")
	}
}

// TestIndexCoverageBoundIsOneEntryPerCataloguedDatabase states the ruled bound
// as the positive half: a catalogued database DOES retain exactly one entry
// however many times it is read, in either freshness, so the bound is "one entry
// per catalogued database" and not "no entries".
func TestIndexCoverageBoundIsOneEntryPerCataloguedDatabase(t *testing.T) {
	ctx := context.Background()
	names := []string{"alpha", "beta", "gamma"}
	source := &fakeIndexCoverageSource{names: names, snap: indexCoverageFixture(),
		gen: Generation{Database: "alpha", Sequence: 2, Digest: "d2"}}
	cov := NewIndexCoverage(slog.Default())
	cov.SetPinnedCohort(pinnedFixtureCohort, 3)

	for round := 0; round < 5; round++ {
		for _, name := range names {
			for _, freshness := range []string{"current", "stamped"} {
				if _, err := cov.Read(ctx, source, seam.PalaceIndexCoverageQuery{
					Database: name, Freshness: freshness}); err != nil {
					t.Fatalf("round %d %s read of %q: %v", round, freshness, name, err)
				}
			}
		}
	}

	cov.mu.Lock()
	defer cov.mu.Unlock()
	if len(cov.states) != len(names) {
		t.Fatalf("retained state = %d entries after 30 reads of %d catalogued databases, want %d",
			len(cov.states), len(names), len(names))
	}
	for _, name := range names {
		st, ok := cov.states[name]
		if !ok {
			t.Fatalf("catalogued database %q retained no state after a current read", name)
		}
		if st.state != ProjectionReady {
			t.Fatalf("catalogued database %q state = %s, want %s",
				name, st.state, ProjectionReady)
		}
	}
	// Discard is still the only way an entry leaves, and it drops exactly one.
	cov.mu.Unlock()
	cov.Discard("beta")
	cov.mu.Lock()
	if _, ok := cov.states["beta"]; ok {
		t.Fatal("Discard left beta's derived state behind")
	}
	if len(cov.states) != len(names)-1 {
		t.Fatalf("after one Discard the map holds %d entries, want %d", len(cov.states), len(names)-1)
	}
}
