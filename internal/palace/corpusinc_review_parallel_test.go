//go:build !palacescale

package palace

// corpusinc_review_parallel_test.go — corpusinc_review (gormlin_bugs:580 and
// :570): one shared long-lived service answers six conversations at once
// while a writer lands random real writes (with the automatic embedder
// running too). Each conversation keeps every ViewSet it acquired and, a third
// of the time, answers again over one of its OLDER ViewSets, and a seventh
// goroutine answers only over the very first ViewSet, so corpora derive
// forwards and backwards from whatever the slot holds while other recalls
// derive from it. Afterwards every answer must equal a brand new service's
// over the same ViewSet. Run under -race: no retained or derived corpus (nor
// the flat FieldStats and AnchorIndex every derived one shares) may be
// written once published.

import (
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type crAnswer struct {
	views   ViewSet
	dbs     []string
	opts    seam.RecallOptions
	vector  []float32
	profile seam.PalaceEmbeddingProfile
	page    string
}

func (s *RecallService) crSlots() map[recallCorpusSlot]recallCorpusHeld {
	s.corpora.mu.Lock()
	defer s.corpora.mu.Unlock()
	out := map[recallCorpusSlot]recallCorpusHeld{}
	for k, v := range s.corpora.slots {
		out[k] = v
	}
	return out
}

func crRandomRecall(r *rand.Rand) ([]string, seam.RecallOptions) {
	words := make([]string, 1+r.IntN(4))
	for i := range words {
		words[i] = crVocab[r.IntN(len(crVocab))]
	}
	opts := seam.RecallOptions{Query: strings.Join(words, " "), Archive: crArchives[r.IntN(3)],
		AuthorityIntent: []string{"current", "historical"}[r.IntN(2)], Limit: 1 + r.IntN(20), GraphExpand: r.IntN(4) == 0,
		GraphContext: r.IntN(5) == 0}
	return [][]string{{"main"}, {"pokedex"}, {"main", "pokedex"}}[r.IntN(3)], opts
}

func TestCorpusincReviewParallelRecallsOverOldAndNewGenerations(t *testing.T) {
	w := newCRWorld(t, 4242, 3, true)
	// The shared service logs nowhere: a logging handler's mutex orders every
	// recall goroutine after the last one and hides exactly the races this
	// test is for (a write into a published overlay went unreported with it).
	quiet := slog.New(slog.DiscardHandler)
	authority := NewAuthorityProjection(w.store, quiet)
	w.svc = NewRecallService(w.store, NewStoreRecallEmbedder(w.store), authority, authority, quiet)
	w.svc.deltaFloor = 3
	for range 40 {
		w.saveNew("main")
	}
	for range 20 {
		w.saveNew("pokedex")
	}
	first, err := w.store.AcquireViews(w.ctx, crDBs)
	if err != nil {
		t.Fatal(err)
	}
	embed := NewStoreRecallEmbedder(w.store)
	answers := make(chan crAnswer, 256)
	errs := make(chan error, 256)
	recall := func(r *rand.Rand, views ViewSet) {
		dbs, opts := crRandomRecall(r)
		vector, profile, err := embed.EmbedRecallQuery(w.ctx, opts.Query)
		if err != nil {
			errs <- err
			return
		}
		page, err := w.svc.recallOnViews(w.ctx, views, dbs, opts, vector, profile)
		if err != nil {
			errs <- fmt.Errorf("%v %+v: %w", dbs, opts, err)
			return
		}
		answers <- crAnswer{views: views, dbs: dbs, opts: opts, vector: vector, profile: profile, page: crPage(page)}
	}
	var wg sync.WaitGroup
	var kept sync.Mutex
	var all []ViewSet
	for c := range 6 {
		wg.Add(1)
		go func(c int) {
			defer wg.Done()
			r := rand.New(rand.NewPCG(uint64(c), 570))
			var mine []ViewSet
			for range 15 {
				if len(mine) > 0 && r.IntN(3) == 0 {
					recall(r, mine[r.IntN(len(mine))]) // an older generation
					continue
				}
				views, err := w.store.AcquireViews(w.ctx, crDBs)
				if err != nil {
					errs <- err
					return
				}
				mine = append(mine, views)
				kept.Lock()
				all = append(all, views)
				kept.Unlock()
				recall(r, views)
			}
		}(c)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		r := rand.New(rand.NewPCG(99, 570))
		for range 15 {
			recall(r, first) // the oldest generation, over and over
		}
	}()
	writes := make([]string, 0, 80)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 80 {
			writes = append(writes, w.write())
		}
	}()
	wg.Wait()
	close(answers)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	n := 0
	for a := range answers {
		page, err := crFresh(w.store).recallOnViews(w.ctx, a.views, a.dbs, a.opts, a.vector, a.profile)
		if err != nil {
			t.Fatal(err)
		}
		if want := crPage(page); want != a.page {
			t.Fatalf("a parallel recall %v %+v answered differently from a fresh rebuild over its own views:\n got %s\nwant %s", a.dbs, a.opts, a.page, want)
		}
		n++
	}
	first.Release()
	for _, views := range all {
		views.Release()
	}
	derived := 0
	for _, held := range w.svc.crSlots() {
		if held.corpus.stats.derived != nil {
			derived++
		}
	}
	t.Logf("%d parallel answers equal a fresh rebuild's; %d writes landed underneath; %d retained corpora are derived", n, len(writes), derived)
	if n != 105 {
		t.Fatalf("want 105 answers: %d", n)
	}
}
