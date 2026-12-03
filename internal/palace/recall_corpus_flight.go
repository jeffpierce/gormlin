package palace

// recall_corpus_flight.go — Gormlin-native. One build at a time per retained
// recall corpus: per database, selection and Generation (gormlin_bugs:580,
// corpusinc review of 616fe42a8).
//
// A cold whiff at 30,000 memories built the same corpus twice at once (its
// queries ran together: 9,846 and 9,985 ms in the builder's run, 14.9 and
// 15.2 s in the reviewer's), paying the CPU twice and holding two corpora's
// heap while it did. Now the first caller for a key starts the derivation or
// rebuild (recall_corpus_next.go) in a goroutine of its own, over its own
// borrow of the same published engine and with a context that keeps the
// caller's values but not its cancellation; every caller, that one included,
// waits for the build or for its own context. A caller that gives up returns
// its context's error and the build goes on for the others, and retains its
// corpus when it ends as before. The flight is removed when the build ends,
// whether it succeeded, failed or panicked, so a failure poisons nothing: the
// next caller finds the retained corpus or starts a new build. Joining a
// build in flight and giving up on one are each one DEBUG; a failed build is
// one WARN, because a recall may no longer be waiting to report it.

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type recallCorpusFlight struct {
	done    chan struct{}
	started time.Time
	corpus  *recallCorpus
	delta   recallCorpusDelta
	err     error
	joined  int // callers after the first; under recallCorpusShared.mu
}

// board returns the corpus retained for exactly key, or else the build in
// flight for it, which lead says this caller must start.
func (c *recallCorpusShared) board(key recallCorpusKey) (*recallCorpus, *recallCorpusFlight, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if held := c.getLocked(key); held != nil {
		return held, nil, false
	}
	if f := c.flights[key]; f != nil {
		f.joined++
		return nil, f, false
	}
	if c.flights == nil {
		c.flights = map[recallCorpusKey]*recallCorpusFlight{}
	}
	f := &recallCorpusFlight{done: make(chan struct{}), started: time.Now()}
	c.flights[key] = f
	return nil, f, true
}

// land ends f: later callers find the retained corpus, or start anew.
func (c *recallCorpusShared) land(key recallCorpusKey, f *recallCorpusFlight) {
	c.mu.Lock()
	if c.flights[key] == f {
		delete(c.flights, key)
	}
	c.mu.Unlock()
	close(f.done)
}

// sharedRecallCorpus is view's retained corpus, built once however many
// callers ask for it at the same time; joined reports that another caller's
// build answered this one.
func (s *RecallService) sharedRecallCorpus(ctx context.Context, view *storeView, normalized recallNormalized,
	profile seam.PalaceEmbeddingProfile, key recallCorpusKey, log *slog.Logger) (_ *recallCorpus, _ recallCorpusDelta, joined bool, _ error) {
	held, f, lead := s.corpora.board(key)
	if held != nil { // retained by a build that landed since the get
		return held, recallCorpusDelta{corpus: held, source: corpusSourceReused}, false, nil
	}
	if lead {
		if pinned := view.pin(); pinned != nil {
			go s.flyRecallCorpus(context.WithoutCancel(ctx), f, pinned, pinned, normalized, profile, key, log)
		} else {
			s.flyRecallCorpus(ctx, f, view, nil, normalized, profile, key, log) // released: fails here as it always did
		}
	} else {
		log.Debug("recall corpus joined a build in flight", "gen_seq", key.sequence, "archive", key.archive, "intent", key.intent,
			"in_flight_ms", time.Since(f.started).Milliseconds(), "effect", "waits for that build instead of building the same corpus again")
	}
	waiting := time.Now()
	select {
	case <-f.done:
	case <-ctx.Done():
		log.Debug("recall corpus wait abandoned", "gen_seq", key.sequence, "archive", key.archive, "intent", key.intent,
			"cause", context.Cause(ctx), "waited_ms", time.Since(waiting).Milliseconds(),
			"effect", "this recall returns its context's error; the build goes on for the other callers and is retained when it ends")
		return nil, recallCorpusDelta{}, !lead, ctx.Err()
	}
	return f.corpus, f.delta, !lead, f.err
}

// flyRecallCorpus builds f's corpus over view, retains it and lands f, then
// releases own, the flight's own borrow (nil when view is the caller's).
func (s *RecallService) flyRecallCorpus(ctx context.Context, f *recallCorpusFlight, view View, own *storeView,
	normalized recallNormalized, profile seam.PalaceEmbeddingProfile, key recallCorpusKey, log *slog.Logger) {
	defer func() {
		if p := recover(); p != nil {
			f.corpus, f.err = nil, fmt.Errorf("palace: recall corpus build panicked: %v", p)
			log.Error("recall corpus build panicked", "gen_seq", key.sequence, "panic", fmt.Sprint(p), "stack", string(debug.Stack()),
				"effect", "every recall waiting on this build fails; the next recall builds again")
		}
		s.corpora.land(key, f)
		if own != nil {
			own.Release()
		}
	}()
	f.corpus, f.delta, f.err = s.builtRecallCorpus(ctx, view, normalized, profile, key, true, log)
	if f.err != nil {
		log.Warn("recall corpus build failed", "gen_seq", key.sequence, "archive", key.archive, "intent", key.intent, "err", f.err,
			"effect", "every recall waiting on this build returns the error; the next recall builds again")
	}
}

// builtRecallCorpus derives or rebuilds view's corpus and, when shared,
// retains it.
func (s *RecallService) builtRecallCorpus(ctx context.Context, view View, normalized recallNormalized,
	profile seam.PalaceEmbeddingProfile, key recallCorpusKey, shared bool, log *slog.Logger) (*recallCorpus, recallCorpusDelta, error) {
	started := time.Now()
	corpus, delta, err := s.nextRecallCorpus(ctx, view, normalized, profile, key, shared, log)
	if err != nil || !shared {
		return corpus, delta, err
	}
	replaced, size, retained := s.corpora.put(key, corpus, time.Since(started), log)
	// approx_bytes is the whole heap this corpus keeps alive, derived from
	// the real sizes of its pool and maps (recall_corpus_footprint.go);
	// text_bytes and vector_bytes are the pool's share of it.
	log.Debug("recall_corpus_retained", "pool", len(corpus.pool), "build_ms", time.Since(started).Milliseconds(),
		"replaced_older_generation", replaced, "approx_bytes", size.owned, "text_bytes", size.text, "vector_bytes", size.vectors,
		"retained_all_databases_bytes", retained)
	return corpus, delta, nil
}

// pin is a borrow of v's engine of its own, released apart from v, or nil
// once v is released.
func (v *storeView) pin() *storeView {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.released || v.snap == nil {
		return nil
	}
	return &storeView{database: v.database, generation: v.generation, log: v.log, source: v.source, held: v.held,
		snap: v.snap, order: v.order}
}
