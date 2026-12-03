//go:build !palacescale

package palace

// recall_corpus_derive_parallel_test.go — derived corpora under parallel
// recalls while writes publish new Generations (gormlin_bugs:580 and :570).
// Eight conversations recall in every mode, each over a ViewSet it keeps;
// a writer saves, rewrites, archives, links and checkpoints underneath. Every
// answer must equal a fresh service's over the very same ViewSet afterwards,
// so a corpus derived from one another recall is still reading answers for
// exactly its own Generation. Under -race this also proves no retained or
// derived corpus is written once it is published.

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDerivedCorporaUnderParallelRecallsAndWrites(t *testing.T) {
	ctx := context.Background()
	quiet := slog.New(slog.DiscardHandler)
	store, err := Open(ctx, t.TempDir(), "main", quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: engineTestServer(t).URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	logs := &syncBuffer{}
	authority := NewAuthorityProjection(store, quiet)
	derived := NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority,
		slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	w := &deriveWorld{t: t, ctx: ctx, store: store, r: rand.New(rand.NewPCG(7, 570)), logs: logs}
	for range 30 {
		w.save(0)
	}
	embed := NewStoreRecallEmbedder(store)
	type answer struct {
		views ViewSet
		opts  seam.RecallOptions
		page  string
	}
	answers := make(chan answer, 128)
	errs := make(chan error, 128)
	var wg sync.WaitGroup
	for c := range 8 {
		wg.Add(1)
		go func(c int) {
			defer wg.Done()
			for i := range 10 {
				opts := deriveModes[(c+i)%len(deriveModes)]
				opts.Query, opts.Limit = deriveWords[(c*7+i)%len(deriveWords)]+" "+deriveWords[(c+3*i)%len(deriveWords)], 8
				views, err := store.AcquireViews(ctx, []string{"main"})
				if err != nil {
					errs <- err
					return
				}
				vector, profile, err := embed.EmbedRecallQuery(ctx, opts.Query)
				if err == nil {
					var page seam.PalaceRecallPage
					if page, err = derived.recallOnViews(ctx, views, []string{"main"}, opts, vector, profile); err == nil {
						answers <- answer{views, opts, pageImage(page)}
						continue
					}
				}
				views.Release()
				errs <- err
			}
		}(c)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 24 {
			w.write()
		}
	}()
	wg.Wait()
	close(answers)
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	fresh := NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority, quiet)
	n := 0
	for a := range answers {
		vector, profile, err := embed.EmbedRecallQuery(ctx, a.opts.Query)
		if err != nil {
			t.Fatal(err)
		}
		page, err := fresh.recallOnViews(ctx, a.views, []string{"main"}, a.opts, vector, profile)
		a.views.Release()
		if err != nil {
			t.Fatal(err)
		}
		if want := pageImage(page); want != a.page {
			t.Fatalf("a parallel recall (%+v) answered differently from a fresh service over its own views:\n got %s\nwant %s", a.opts, a.page, want)
		}
		n++
	}
	text := logs.String()
	derivations := strings.Count(text, `msg="recall corpus derived"`)
	t.Logf("%d parallel answers equal a fresh service's; corpora derived %d, reused %d, rebuilt %d", n, derivations,
		strings.Count(text, `msg="recall corpus reused"`), strings.Count(text, `msg="recall corpus rebuilt"`))
	if n != 80 || derivations == 0 {
		t.Fatalf("expected 80 answers and some derivations: %d answers, %d derived\n%s", n, derivations, tail(text, 2000))
	}
}
