//go:build !palacescale

package palace

// corpusinc_review_check_test.go — corpusinc_review (gormlin_bugs:580): every
// check compares the long-lived service (which derives, reuses or rebuilds)
// with a BRAND NEW service per call (no retained corpus at all, so a full
// rebuild) over the very same ViewSet: the whole page (hits, order, scores,
// evidence, coverage; only observed_at and built_at removed), then the
// retained corpus against buildRecallCorpus: pool, counts, claims, exclusion,
// coverage, every learned term's document frequency, term frequencies, field
// lengths and memberships, the full BM25F and anchor rankings (no limit) for
// three queries, and every learned anchor's posting lists.

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"regexp"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var crStamp = regexp.MustCompile(`"(built_at|observed_at)":"[^"]*"`)

var crArchives = []seam.PalaceArchive{"active", "archived", "all"}

func crPage(page seam.PalaceRecallPage) string {
	raw, _ := json.Marshal(page)
	return crStamp.ReplaceAllString(string(raw), `"$1":"-"`)
}

// crFresh is a service that has never retained anything: every corpus it
// answers from is a full rebuild.
func crFresh(store *Store) *RecallService {
	quiet := slog.New(slog.DiscardHandler)
	authority := NewAuthorityProjection(store, quiet)
	return NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority, quiet)
}

// check compares one to three random recalls over a fresh ViewSet, keeps the
// ViewSet now and then, and now and then answers over an older kept one (the
// slot has moved past it, so its corpus derives backwards).
func (w *crWorld) check(stage string) {
	views, err := w.store.AcquireViews(w.ctx, crDBs)
	if err != nil {
		w.t.Fatalf("%s: views: %v", stage, err)
	}
	w.checks++
	for range 1 + w.r.IntN(3) {
		w.compare(stage, views)
	}
	if w.r.IntN(6) == 0 && len(w.held) < 3 {
		w.held = append(w.held, views)
	} else {
		views.Release()
	}
	if len(w.held) > 0 && w.r.IntN(5) == 0 {
		at := w.r.IntN(len(w.held))
		old := w.held[at]
		w.held = append(w.held[:at], w.held[at+1:]...)
		w.compare(stage+" [older kept views]", old)
		w.counts["older_views"]++
		old.Release()
	}
}

func (w *crWorld) compare(stage string, views ViewSet) {
	t := w.t
	t.Helper()
	opts := seam.RecallOptions{Query: w.query(), Archive: crArchives[w.r.IntN(3)], AuthorityIntent: []string{"current", "historical"}[w.r.IntN(2)],
		Limit: 1 + w.r.IntN(30), GraphExpand: w.r.IntN(4) == 0, GraphContext: w.r.IntN(5) == 0}
	if w.r.IntN(3) == 0 {
		opts.GraphTopN = 1 + w.r.IntN(4)
	}
	dbs := [][]string{{"main"}, {"pokedex"}, {"main", "pokedex"}, {"pokedex", "main"}}[w.r.IntN(4)]
	vector, profile, err := NewStoreRecallEmbedder(w.store).EmbedRecallQuery(w.ctx, opts.Query)
	if err != nil {
		t.Fatalf("%s: embed query: %v", stage, err)
	}
	if w.r.IntN(5) == 0 {
		vector = nil // the dense arm cannot run: keyword-only
	}
	fresh := crFresh(w.store)
	got, gotErr := w.svc.recallOnViews(w.ctx, views, dbs, opts, vector, profile)
	want, wantErr := fresh.recallOnViews(w.ctx, views, dbs, opts, vector, profile)
	if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
		t.Fatalf("%s: %v %+v: error %v, a fresh rebuild's %v", stage, dbs, opts, gotErr, wantErr)
	}
	if g, wt := crPage(got), crPage(want); g != wt {
		_, tail := w.log.snapshot()
		t.Fatalf("%s: %v %+v answered differently from a fresh full rebuild:\n got %s\nwant %s\n%s", stage, dbs, opts, g, wt, tail)
	}
	w.counts["pages"]++
	w.counts[fmt.Sprintf("hits>0=%v", got.Count > 0)]++
	w.counts["search_method="+got.SearchMethod]++
	if os.Getenv("GORMLIN_CR_PAGES_ONLY") == "1" {
		return // pages alone (to show the page comparison catches a fault by itself)
	}
	normalized, err := recallNormalize(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, db := range dbs {
		view, _ := views.View(db)
		held, _, err := w.svc.recallCorpusFor(w.ctx, view, normalized, profile, slog.New(slog.DiscardHandler))
		built, err2 := fresh.buildRecallCorpus(w.ctx, view, normalized, profile, slog.New(slog.DiscardHandler))
		if err != nil || err2 != nil {
			t.Fatalf("%s: corpus %s: %v / %v", stage, db, err, err2)
		}
		if diff := w.corpusDiff(db, held, built); diff != "" {
			_, tail := w.log.snapshot()
			t.Fatalf("%s: %s %+v: the retained corpus differs from a full rebuild: %s\n%s", stage, db, opts, diff, tail)
		}
		w.counts["corpora"]++
	}
}

func (w *crWorld) corpusDiff(db string, got, want *recallCorpus) string {
	switch {
	case got == nil || want == nil:
		return "missing corpus"
	case !reflect.DeepEqual(got.pool, want.pool):
		return fmt.Sprintf("pool %d members, want %d", len(got.pool), len(want.pool))
	case got.scanned != want.scanned || got.excluded != want.excluded:
		return fmt.Sprintf("scanned/excluded %d/%d, want %d/%d", got.scanned, got.excluded, want.scanned, want.excluded)
	case !reflect.DeepEqual(got.authorityClaims, want.authorityClaims) || !reflect.DeepEqual(got.graphClaims, want.graphClaims):
		return "claims differ"
	case !crSameSet(got.excludedSet, want.excludedSet):
		return fmt.Sprintf("exclusion %v, want %v", got.excludedSet, want.excludedSet)
	}
	if g, wt := crCoverage(got.coverage), crCoverage(want.coverage); g != wt {
		return fmt.Sprintf("coverage\n got %s\nwant %s", g, wt)
	}
	gs, ws := got.stats, want.stats
	if gs.TotalDocuments() != ws.TotalDocuments() {
		return fmt.Sprintf("documents %d, want %d", gs.TotalDocuments(), ws.TotalDocuments())
	}
	ids := map[int64]struct{}{}
	for id := range w.seen[db] {
		ids[id] = struct{}{}
	}
	for id := range want.pool {
		ids[id] = struct{}{}
	}
	terms := crSortedTerms(w.terms)
	tfTerms := terms
	if w.checks%5 != 0 && len(terms) > 12 {
		tfTerms = make([]string, 12)
		for i := range tfTerms {
			tfTerms[i] = terms[w.r.IntN(len(terms))]
		}
	}
	for _, field := range fieldStatsFields {
		if gs.AverageLength(field) != ws.AverageLength(field) {
			return fmt.Sprintf("%s average length %v, want %v", field, gs.AverageLength(field), ws.AverageLength(field))
		}
		for _, term := range terms {
			if g, wt := gs.DocumentFrequency(field, term), ws.DocumentFrequency(field, term); g != wt {
				return fmt.Sprintf("df(%s, %q) %d, want %d", field, term, g, wt)
			}
		}
		for id := range ids {
			if gs.hasDocument(id) != ws.hasDocument(id) || gs.FieldLength(field, id) != ws.FieldLength(field, id) {
				return fmt.Sprintf("document %d %s: member %v length %d, want %v %d", id, field, gs.hasDocument(id),
					gs.FieldLength(field, id), ws.hasDocument(id), ws.FieldLength(field, id))
			}
			for _, term := range tfTerms {
				if g, wt := gs.TermFrequency(field, id, term), ws.TermFrequency(field, id, term); g != wt {
					return fmt.Sprintf("tf(%s, %d, %q) %d, want %d", field, id, term, g, wt)
				}
			}
		}
	}
	for _, query := range []string{w.text(1), w.text(3), w.text(8)} {
		if g, wt := BM25FCandidates(gs, got.pool, query, 0), BM25FCandidates(ws, want.pool, query, 0); !reflect.DeepEqual(g, wt) {
			return fmt.Sprintf("full BM25F ranking for %q: %d candidates, want %d", query, len(g), len(wt))
		}
		if g, wt := recallAnchorCandidates(got.anchors, query, got.pool, 0), recallAnchorCandidates(want.anchors, query, want.pool, 0); !reflect.DeepEqual(g, wt) {
			return fmt.Sprintf("full anchor ranking for %q: %v, want %v", query, g, wt)
		}
	}
	for anchor := range w.anchors {
		if g, wt := got.anchors.LookupNormalized(anchor.Normalized), want.anchors.LookupNormalized(anchor.Normalized); !slices.Equal(g, wt) {
			return fmt.Sprintf("anchor %q: %v, want %v", anchor.Normalized, g, wt)
		}
		if g, wt := got.anchors.LookupKind(anchor.Kind, anchor.Normalized), want.anchors.LookupKind(anchor.Kind, anchor.Normalized); !slices.Equal(g, wt) {
			return fmt.Sprintf("anchor %s %q: %v, want %v", anchor.Kind, anchor.Normalized, g, wt)
		}
	}
	return ""
}

func crSameSet(a, b map[int64]struct{}) bool {
	if len(a) != len(b) {
		return false
	}
	for id := range a {
		if _, ok := b[id]; !ok {
			return false
		}
	}
	return true
}

func crCoverage(c seam.PalaceRecallCoverage) string {
	raw, _ := json.Marshal(c)
	return crStamp.ReplaceAllString(string(raw), `"$1":"-"`)
}
