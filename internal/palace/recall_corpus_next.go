package palace

// recall_corpus_next.go — Gormlin-native. The decision point for a recall
// corpus no retained corpus answers exactly (recall_corpus.go): derive it
// from the corpus retained for an earlier Generation of the same database and
// selection (recall_corpus_derive.go), or rebuild it whole. A derivation is
// DEBUG with its timings; every rebuild is one INFO naming its cause
// (jeff:215: Info, this happened). The palace.recall unit carries
// corpus_source (reused, derived or rebuilt), corpus_build_ms and
// changed_memories; a recall over several databases records the costliest
// source, the summed milliseconds and the summed changes.

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	corpusSourceReused  = "reused"
	corpusSourceDerived = "derived"
	corpusSourceRebuilt = "rebuilt"
)

// nextRecallCorpus derives or rebuilds view's corpus. A rebuilt shared corpus
// is measured here, before anything else can read it.
func (s *RecallService) nextRecallCorpus(ctx context.Context, view View, normalized recallNormalized,
	profile seam.PalaceEmbeddingProfile, key recallCorpusKey, shared bool, log *slog.Logger) (*recallCorpus, recallCorpusDelta, error) {
	started := time.Now()
	delta := recallCorpusDelta{cause: "narrowed_pool"} // a pool narrowed past the archive filter is never retained
	var from recallCorpusKey
	if shared {
		delta.cause = "no_retained_corpus"
		var prev *recallCorpus
		if prev, from = s.corpora.latest(key); prev != nil && from == key {
			return prev, recallCorpusDelta{corpus: prev, source: corpusSourceReused}, nil // put by a concurrent recall since the get
		} else if prev != nil {
			var err error
			if delta, err = s.deriveRecallCorpus(ctx, prev, view, normalized, profile, log); err != nil {
				return nil, delta, err
			}
			if delta.corpus != nil {
				log.Debug("recall corpus "+delta.source, "from_gen_seq", from.sequence, "changed_memories", delta.changed,
					"reindexed_memories", delta.indexed, "claims_rebuilt", delta.claimsRebuilt, "overlay_memories", delta.overlay,
					"delta_limit", delta.limit, "pool", len(delta.corpus.pool), "diff_ms", delta.diff.Milliseconds(),
					"claims_ms", delta.claims.Milliseconds(), "apply_ms", delta.apply.Milliseconds(),
					"coverage_ms", delta.coverage.Milliseconds(), "build_ms", time.Since(started).Milliseconds())
				return delta.corpus, delta, nil
			}
		}
	}
	corpus, err := s.buildRecallCorpus(ctx, view, normalized, profile, log)
	if err != nil {
		return nil, delta, err
	}
	if shared {
		corpus.source = markEngine(viewEngine(view))
		corpus.poolSize, corpus.size, corpus.sized = recallPoolSize(corpus.pool), measureRecallCorpus(corpus), true
		corpus.baseBytes = corpus.size.owned - corpus.poolSize.owned - recallClaimsBytes(corpus) - corpus.source.bytes()
	}
	delta.corpus, delta.source = corpus, corpusSourceRebuilt
	args := []any{"cause", delta.cause, "pool", len(corpus.pool), "memories", corpus.scanned, "build_ms", time.Since(started).Milliseconds()}
	if from.database != "" {
		args = append(args, "from_gen_seq", from.sequence, "changed_memories", delta.changed, "overlay_memories", delta.overlay,
			"delta_limit", delta.limit)
	}
	log.Info("recall corpus rebuilt", append(args, "effect", "recall answers from a fresh corpus; later generations derive from it")...)
	return corpus, delta, nil
}

// latest is the corpus retained in key's slot, and its key: another
// Generation's, or key's own when a concurrent recall put it since the get.
// It does not count as a use: the caller replaces or re-puts it.
func (c *recallCorpusShared) latest(key recallCorpusKey) (*recallCorpus, recallCorpusKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	held, ok := c.slots[recallCorpusSlotOf(key)]
	if !ok || held.key.filter != key.filter {
		return nil, recallCorpusKey{}
	}
	return held.corpus, held.key
}

// footprint is the corpus's measured heap: carried once it is sized,
// measured now otherwise.
func (c *recallCorpus) footprint() recallCorpusSize {
	if c.sized {
		return c.size
	}
	return measureRecallCorpus(c)
}

// recallCorpusReceipt folds every corpus one recall unit used.
type recallCorpusReceipt struct {
	mu      sync.Mutex
	source  string
	buildMS int64
	changed int
}

type recallCorpusReceiptKey struct{}

func withRecallCorpusReceipt(ctx context.Context) context.Context {
	return context.WithValue(ctx, recallCorpusReceiptKey{}, &recallCorpusReceipt{})
}

var corpusSourceRank = map[string]int{corpusSourceReused: 1, corpusSourceDerived: 2, corpusSourceRebuilt: 3}

// noteRecallCorpus records one corpus on the recall unit in ctx.
func noteRecallCorpus(ctx context.Context, delta recallCorpusDelta, took time.Duration) {
	unit := diag.UnitFrom(ctx)
	source, ms, changed := delta.source, took.Milliseconds(), delta.changed
	if r, ok := ctx.Value(recallCorpusReceiptKey{}).(*recallCorpusReceipt); ok && r != nil {
		r.mu.Lock()
		if corpusSourceRank[source] < corpusSourceRank[r.source] {
			source = r.source
		}
		r.source, r.buildMS, r.changed = source, r.buildMS+ms, r.changed+changed
		ms, changed = r.buildMS, r.changed
		r.mu.Unlock()
	}
	unit.Set("corpus_source", source)
	unit.Set("corpus_build_ms", ms)
	unit.Set("changed_memories", changed)
	if delta.source == corpusSourceRebuilt {
		unit.Set("corpus_rebuild_cause", delta.cause)
	}
}
