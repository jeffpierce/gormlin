//go:build !palacescale

package palace

// corpusinc_review2_parallel_test.go - corpusinc_review attempt 2
// (gormlin_bugs:580 and :570): six readers recall while one writer lands
// writes. Readers keep ViewSets for a while (older generations: their corpora
// derive backwards from newer slots, or rebuild), one keeps the very first
// ViewSet to the end, the others take fresh ones; several ask for one key at
// the same time (single-flight). Every page equals a brand-new service's full
// rebuild over the same ViewSet. Run with -race: a write to a published
// corpus (FieldStats, the overlays, the mark, the pool) is a DATA RACE.

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCorpusincReview2ParallelRecallsWhileWritesLand(t *testing.T) {
	cr2Heavy(t)
	w := newCR2World(t, 99173, 0)
	for _, db := range cr2DBs {
		for range 30 {
			w.save(db)
		}
	}
	first, err := w.store.AcquireViews(w.ctx, cr2DBs)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release()
	stop := make(chan struct{})
	var pages, olderPages, failures atomic.Int64
	var wg sync.WaitGroup
	for reader := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewPCG(uint64(reader), 0xfeed))
			var held ViewSet
			heldFor := 0
			for {
				select {
				case <-stop:
					if held != nil {
						held.Release()
					}
					return
				default:
				}
				views, older := first, true
				if reader != 0 {
					if held == nil || heldFor == 0 {
						if held != nil {
							held.Release()
						}
						var acquireErr error
						if held, acquireErr = w.store.AcquireViews(context.Background(), cr2DBs); acquireErr != nil {
							t.Errorf("reader %d: views: %v", reader, acquireErr)
							return
						}
						heldFor = r.IntN(4)
					} else {
						heldFor--
					}
					views, older = held, heldFor > 0
				}
				q := cr2Vocab[r.IntN(len(cr2Vocab))] + " " + cr2Vocab[r.IntN(len(cr2Vocab))]
				opts := seam.RecallOptions{Query: q, Archive: []seam.PalaceArchive{"active", "archived", "all"}[r.IntN(3)],
					AuthorityIntent: []string{"current", "historical"}[r.IntN(2)], Limit: 1 + r.IntN(30)}
				dbs := [][]string{{"dex"}, {"atlas"}, {"dex", "atlas"}}[r.IntN(3)]
				vector, profile, err := NewStoreRecallEmbedder(w.store).EmbedRecallQuery(context.Background(), q)
				if err != nil {
					t.Errorf("reader %d: embed: %v", reader, err)
					return
				}
				got, gotErr := w.svc.recallOnViews(context.Background(), views, dbs, opts, vector, profile)
				fresh := NewRecallService(w.store, NewStoreRecallEmbedder(w.store), NewAuthorityProjection(w.store, slog.New(slog.DiscardHandler)),
					NewAuthorityProjection(w.store, slog.New(slog.DiscardHandler)), slog.New(slog.DiscardHandler))
				want, wantErr := fresh.recallOnViews(context.Background(), views, dbs, opts, vector, profile)
				if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) || cr2JSON(got) != cr2JSON(want) {
					failures.Add(1)
					t.Errorf("reader %d %v %+v (older views %v): got %v %s\nwant %v %s", reader, dbs, opts, older, gotErr, cr2JSON(got), wantErr, cr2JSON(want))
					return
				}
				pages.Add(1)
				if older {
					olderPages.Add(1)
				}
			}
		}()
	}
	deadline := time.Now().Add(time.Duration(cr2Env("GORMLIN_CR2_PARALLEL_MS", 3000)) * time.Millisecond)
	writes := 0
	for time.Now().Before(deadline) && failures.Load() == 0 {
		_ = w.write()
		writes++
		time.Sleep(time.Duration(w.r.IntN(3)) * time.Millisecond)
	}
	close(stop)
	wg.Wait()
	w.dec.mu.Lock()
	defer w.dec.mu.Unlock()
	t.Logf("%d writes landed while 6 readers compared %d pages with a full rebuild (%d over older kept ViewSets); decisions %v; WARN+ %v",
		writes, pages.Load(), olderPages.Load(), w.dec.counts, w.dec.warns)
	if pages.Load() == 0 || writes == 0 {
		t.Fatalf("nothing ran: %d pages, %d writes", pages.Load(), writes)
	}
}
