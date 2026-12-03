//go:build !palacescale

package palace

// corpusinc_review2_check_test.go - one check in the second reviewer's world
// (corpusinc_review2_world_test.go). The oracle is a brand-new service per
// check: it has never retained a corpus, so every corpus it answers from is a
// full rebuild over the same ViewSet. Pages are compared whole (hits, order,
// scores, evidence, coverage; only built_at and observed_at masked); then
// every retained corpus of the long-lived service against buildRecallCorpus:
// pool values, counts, claims, exclusion, coverage, document membership and
// lengths, every term's tf and df for every token any pooled memory or the
// vocabulary holds, full BM25F and anchor rankings, every anchor's postings.

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var cr2Masked = regexp.MustCompile(`"(built_at|observed_at)":"[^"]*"`)

func cr2JSON(v any) string {
	raw, _ := json.Marshal(v)
	return cr2Masked.ReplaceAllString(string(raw), `"$1":"*"`)
}

type cr2Job struct {
	opts   seam.RecallOptions
	dbs    []string
	vector []float32
	got    seam.PalaceRecallPage
	err    error
}

func (w *cr2World) check(stage string) {
	t := w.t
	views, err := w.store.AcquireViews(w.ctx, cr2DBs)
	if err != nil {
		t.Fatalf("%s: views: %v", stage, err)
	}
	defer views.Release()
	w.probe(views)
	var jobs []*cr2Job
	var profile seam.PalaceEmbeddingProfile
	for _, archive := range []seam.PalaceArchive{"active", "archived", "all"} {
		for _, intent := range []string{"current", "historical"} {
			for _, dbs := range [][]string{{"dex"}, {"atlas"}, {"dex", "atlas"}} {
				q := w.text(1 + w.r.IntN(3))
				if w.r.IntN(4) == 0 {
					q = w.word()
				}
				opts := seam.RecallOptions{Query: q, Archive: archive, AuthorityIntent: intent, Limit: 1 + w.r.IntN(40),
					GraphExpand: w.r.IntN(5) == 0, GraphContext: w.r.IntN(6) == 0}
				vector, p, err := NewStoreRecallEmbedder(w.store).EmbedRecallQuery(w.ctx, q)
				if err != nil {
					t.Fatalf("%s: embed %q: %v", stage, q, err)
				}
				if w.r.IntN(5) == 0 {
					vector = nil
				}
				profile = p
				jobs = append(jobs, &cr2Job{opts: opts, dbs: dbs, vector: vector})
			}
		}
	}
	var wg sync.WaitGroup // the long-lived service answers them all at once
	for _, job := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job.got, job.err = w.svc.recallOnViews(w.ctx, views, job.dbs, job.opts, job.vector, profile)
		}()
	}
	wg.Wait()
	fresh := NewRecallService(w.store, NewStoreRecallEmbedder(w.store), NewAuthorityProjection(w.store, slog.New(slog.DiscardHandler)),
		NewAuthorityProjection(w.store, slog.New(slog.DiscardHandler)), slog.New(slog.DiscardHandler))
	for _, job := range jobs {
		want, wantErr := fresh.recallOnViews(w.ctx, views, job.dbs, job.opts, job.vector, profile)
		if fmt.Sprint(job.err) != fmt.Sprint(wantErr) {
			t.Fatalf("%s: %v %+v: error %v, the full rebuild's %v", stage, job.dbs, job.opts, job.err, wantErr)
		}
		if g, x := cr2JSON(job.got), cr2JSON(want); g != x {
			t.Fatalf("%s: %v %+v answers unlike a full rebuild:\n got %s\nwant %s", stage, job.dbs, job.opts, g, x)
		}
		w.stats["pages"]++
		if job.got.Count > 0 {
			w.stats["pages_with_hits"]++
		}
	}
	for _, archive := range []string{"active", "archived", "all"} {
		for _, intent := range []AuthorityIntent{AuthorityIntentCurrent, AuthorityIntentHistorical} {
			normalized := recallNormalized{Filter: RecallPoolFilter{Archive: archive}, Intent: intent}
			for _, db := range cr2DBs {
				view, _ := views.View(db)
				key := recallCorpusKeyFor(view, normalized, profile)
				held := w.svc.corpora.get(key)
				if held == nil {
					w.stats["corpus_not_retained"]++
					continue
				}
				built, err := fresh.buildRecallCorpus(w.ctx, view, normalized, profile, slog.New(slog.DiscardHandler))
				if err != nil {
					t.Fatalf("%s: build %s: %v", stage, db, err)
				}
				if diff := cr2CorpusDiff(held, built); diff != "" {
					t.Fatalf("%s: %s %s/%s: the retained corpus differs from a full rebuild: %s", stage, db, archive, intent, diff)
				}
				w.stats["corpora"]++
				if held.stats.derived != nil {
					w.stats["corpora_overlaid"]++
				}
			}
		}
	}
}

func cr2CorpusDiff(got, want *recallCorpus) string {
	switch {
	case !reflect.DeepEqual(got.pool, want.pool):
		return fmt.Sprintf("pool: %d members, want %d", len(got.pool), len(want.pool))
	case got.scanned != want.scanned || got.excluded != want.excluded:
		return fmt.Sprintf("scanned/excluded %d/%d, want %d/%d", got.scanned, got.excluded, want.scanned, want.excluded)
	case !reflect.DeepEqual(got.authorityClaims, want.authorityClaims) || !reflect.DeepEqual(got.graphClaims, want.graphClaims):
		return "claims"
	case len(got.excludedSet) != len(want.excludedSet):
		return fmt.Sprintf("exclusion %v, want %v", got.excludedSet, want.excludedSet)
	case cr2JSON(got.coverage) != cr2JSON(want.coverage):
		return fmt.Sprintf("coverage\n got %s\nwant %s", cr2JSON(got.coverage), cr2JSON(want.coverage))
	}
	for id := range want.excludedSet {
		if _, ok := got.excludedSet[id]; !ok {
			return fmt.Sprintf("exclusion lacks %d", id)
		}
	}
	terms := map[string]struct{}{}
	anchors := map[anchorIdentity]struct{}{}
	learn := func(m *Memory) {
		for _, field := range fieldStatsFields {
			for _, term := range fieldStatsMemoryTokens(m, field) {
				terms[term] = struct{}{}
			}
		}
		for _, a := range memoryAnchors(m) {
			anchors[anchorIdentity{Kind: a.Kind, Normalized: a.Normalized}] = struct{}{}
		}
	}
	for _, word := range cr2Vocab {
		learn(&Memory{Content: word})
	}
	for _, m := range want.pool {
		learn(&m)
	}
	gs, ws := got.stats, want.stats
	if gs.TotalDocuments() != ws.TotalDocuments() {
		return fmt.Sprintf("documents %d, want %d", gs.TotalDocuments(), ws.TotalDocuments())
	}
	for _, field := range fieldStatsFields {
		if gs.AverageLength(field) != ws.AverageLength(field) {
			return fmt.Sprintf("%s average length %v, want %v", field, gs.AverageLength(field), ws.AverageLength(field))
		}
		for term := range terms {
			if g, x := gs.DocumentFrequency(field, term), ws.DocumentFrequency(field, term); g != x {
				return fmt.Sprintf("df(%s,%q) %d, want %d", field, term, g, x)
			}
		}
		for id := range want.pool {
			if !gs.hasDocument(id) || gs.FieldLength(field, id) != ws.FieldLength(field, id) {
				return fmt.Sprintf("doc %d %s: member %v length %d, want %d", id, field, gs.hasDocument(id), gs.FieldLength(field, id), ws.FieldLength(field, id))
			}
			for term := range terms {
				if g, x := gs.TermFrequency(field, id, term), ws.TermFrequency(field, id, term); g != x {
					return fmt.Sprintf("tf(%s,%d,%q) %d, want %d", field, id, term, g, x)
				}
			}
		}
	}
	ranked := slices.Sorted(maps.Keys(terms)) // full rankings for every 7th term, and for all of them together
	for i := 0; i < len(ranked); i += 7 {
		if g, x := BM25FCandidates(gs, got.pool, ranked[i], 0), BM25FCandidates(ws, want.pool, ranked[i], 0); !reflect.DeepEqual(g, x) {
			return fmt.Sprintf("BM25F ranking for %q differs", ranked[i])
		}
	}
	if all := strings.Join(ranked, " "); !reflect.DeepEqual(BM25FCandidates(gs, got.pool, all, 0), BM25FCandidates(ws, want.pool, all, 0)) {
		return "BM25F ranking for every term at once differs"
	}
	for a := range anchors {
		if g, x := got.anchors.LookupNormalized(a.Normalized), want.anchors.LookupNormalized(a.Normalized); !slices.Equal(g, x) {
			return fmt.Sprintf("anchor %q: %v, want %v", a.Normalized, g, x)
		}
		if g, x := got.anchors.LookupKind(a.Kind, a.Normalized), want.anchors.LookupKind(a.Kind, a.Normalized); !slices.Equal(g, x) {
			return fmt.Sprintf("anchor %s %q: %v, want %v", a.Kind, a.Normalized, g, x)
		}
		q := a.Normalized
		if g, x := recallAnchorCandidates(got.anchors, q, got.pool, 0), recallAnchorCandidates(want.anchors, q, want.pool, 0); !reflect.DeepEqual(g, x) {
			return fmt.Sprintf("anchor ranking for %q differs", q)
		}
	}
	return ""
}
