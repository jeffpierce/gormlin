package palace

// recall_corpus.go — Gormlin-native. Stages 1 through 3 of a recall call build,
// over one View, everything that does not depend on the query text: the claims
// snapshot, the derived exclusion, the pool, the field statistics, the anchor
// index and the scoped coverage. An operation that asks several queries of the
// same Generation (the automatic whiff asks one per prompt segment) carries a
// corpus cache in its context, and every query after the first reuses that work
// instead of rebuilding it. The cache key holds everything the work reads, the
// Generation included, so a cached corpus never answers for other bytes. Every
// recall's corpora, explicit or whiff, are also retained by the service across
// calls, one per database and selection (recall_corpus_shared.go).

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recallCorpus is one View's query-independent recall state. Nothing in it is
// written after it is built: the arms only read the statistics, the index and
// the pool.
type recallCorpus struct {
	authorityClaims, graphClaims []ClassedSemanticEdge
	pool                         map[int64]Memory
	scanned, excluded            int
	stats                        *FieldStats
	anchors                      *AnchorIndex
	coverage                     seam.PalaceRecallCoverage

	// What a later Generation's corpus is derived against
	// (recall_corpus_derive.go): the mark of the published engine this
	// corpus was built from, which keeps none of it alive
	// (recall_corpus_mark.go; nil when unretained or its View had none), and
	// the authority exclusion it used.
	source      *recallEngineMark
	excludedSet map[int64]struct{}
	// size is the corpus's measured heap once sized; poolSize is the pool's
	// share of it and baseBytes the flat statistics and anchors a derived
	// corpus shares with the corpus it was derived from.
	size, poolSize recallCorpusSize
	baseBytes      int64
	sized          bool

	// walk is the graph walk index of the claims (recall_corpus_walk.go).
	walk *graphWalkSlot
}

// recallCorpusKey is everything a corpus build reads. filter is the whole pool
// filter: an operation's cache must never answer an unfiltered query with a
// pool another query narrowed (engine_review follow-up 3).
type recallCorpusKey struct {
	database string
	sequence uint64
	digest   string
	graph    uint64
	archive  string
	intent   AuthorityIntent
	cohort   VectorCohort
	revision uint64
	filter   RecallPoolFilter
}

type recallCorpusCache struct {
	mu      sync.Mutex
	entries map[recallCorpusKey]*recallCorpus
}

type recallCorpusCacheKey struct{}

// withRecallCorpusCache gives one operation its own corpus cache. Every recall
// also reuses the service's retained corpus for the same Generation.
func withRecallCorpusCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, recallCorpusCacheKey{}, &recallCorpusCache{entries: map[recallCorpusKey]*recallCorpus{}})
}

// recallCorpusFor returns this View's corpus, built now or reused from the
// operation's cache, and whether it was reused.
func (s *RecallService) recallCorpusFor(ctx context.Context, view View, normalized recallNormalized,
	profile seam.PalaceEmbeddingProfile, log *slog.Logger) (*recallCorpus, bool, error) {
	key := recallCorpusKeyFor(view, normalized, profile)
	cache, _ := ctx.Value(recallCorpusCacheKey{}).(*recallCorpusCache)
	unit := diag.UnitFrom(ctx)
	if cache != nil {
		cache.mu.Lock()
		cached := cache.entries[key]
		cache.mu.Unlock()
		if cached != nil {
			unit.Count("corpus.reused_operation", 1)
			noteRecallCorpus(ctx, recallCorpusDelta{source: corpusSourceReused}, 0)
			return cached, true, nil
		}
	}
	// A corpus an earlier recall or whiff built for this exact Generation and
	// selection answers for it: explicit recall shares the retained corpora
	// too (gormlin_bugs:580), so a recall pays the build once per Generation.
	// A pool narrowed by any filter field but the archive is built for its own
	// call and never retained.
	shared := normalized.Filter == RecallPoolFilter{Archive: normalized.Filter.Archive}
	if held := s.corpora.get(key); shared && held != nil {
		if cache != nil {
			cache.mu.Lock()
			cache.entries[key] = held
			cache.mu.Unlock()
		}
		unit.Count("corpus.reused_retained", 1)
		noteRecallCorpus(ctx, recallCorpusDelta{source: corpusSourceReused}, 0)
		return held, true, nil
	}
	// Otherwise derived from the corpus retained for an earlier Generation,
	// or rebuilt (one INFO naming why) (recall_corpus_next.go), once for
	// every caller asking at the same time (recall_corpus_flight.go).
	started := time.Now()
	var corpus *recallCorpus
	var delta recallCorpusDelta
	var joined bool
	var err error
	if store, ok := view.(*storeView); ok && shared {
		corpus, delta, joined, err = s.sharedRecallCorpus(ctx, store, normalized, profile, key, log)
	} else {
		corpus, delta, err = s.builtRecallCorpus(ctx, view, normalized, profile, key, shared, log)
	}
	if err != nil {
		return nil, false, err
	}
	unit.Count("corpus."+delta.source, 1)
	if joined {
		// corpus_build_ms is then this recall's wait for the other's build.
		unit.Count("corpus.joined_in_flight", 1)
		unit.Set("corpus_joined_in_flight", true)
	}
	noteRecallCorpus(ctx, delta, time.Since(started))
	if cache != nil {
		cache.mu.Lock()
		cache.entries[key] = corpus
		cache.mu.Unlock()
	}
	return corpus, delta.source == corpusSourceReused, nil
}

func recallCorpusKeyFor(view View, normalized recallNormalized, profile seam.PalaceEmbeddingProfile) recallCorpusKey {
	gen := view.Generation()
	return recallCorpusKey{database: view.Database(), sequence: gen.Sequence, digest: gen.Digest, graph: gen.GraphRevision,
		archive: normalized.Filter.Archive, intent: normalized.Intent, cohort: recallCohort(profile), revision: profile.ConfigRevision,
		filter: normalized.Filter}
}

// buildRecallCorpus is stages 1 through 3 for one View: the claims snapshot,
// the pool under the derived exclusion, the corpus artifacts rebuilt over
// exactly that pool, and the scoped coverage the dense arm is qualified by.
func (s *RecallService) buildRecallCorpus(ctx context.Context, view View, normalized recallNormalized,
	profile seam.PalaceEmbeddingProfile, log *slog.Logger) (*recallCorpus, error) {
	database := view.Database()
	authorityClaims, graphClaims, skipped, err := GraphAndAuthorityClaims(ctx, database, view)
	if err != nil {
		return nil, err
	}
	if skipped > 0 {
		log.Warn("recall_claims", "skipped", skipped, "cause", "edge_lift_refused")
	}
	excluded, err := s.excludedIDs(ctx, database, normalized.Intent, authorityClaims, log)
	if err != nil {
		return nil, err
	}
	pool, ordered, scanned, excludedCount, err := recallPool(ctx, view, normalized.Filter, excluded)
	if err != nil {
		return nil, err
	}
	log.Debug("recall_pool", "scanned", scanned, "pool", len(pool), "excluded_authority", excludedCount)
	corpus := &recallCorpus{authorityClaims: authorityClaims, graphClaims: graphClaims, pool: pool,
		scanned: scanned, excluded: excludedCount, stats: NewFieldStats(), anchors: NewAnchorIndex(), walk: &graphWalkSlot{},
		excludedSet: excluded}
	corpus.stats.Rebuild(ordered)
	corpus.anchors.Rebuild(ordered)
	corpus.coverage, err = s.recallCoverage(ctx, recallLocal{view: view, pool: pool}, recallCohort(profile), profile,
		seam.PalaceArchive(normalized.Filter.Archive))
	if err != nil {
		return nil, err
	}
	return corpus, nil
}
