//go:build !palacescale

package palace

// walframes_review_corpus_test.go — walframes review of engine_review
// follow-ups 2 and 3 (731da30e7): parallel recalls in every mode through the
// real RecallService under a byte budget so small that every put evicts
// corpora other recalls are still reading. Each answer must equal a fresh,
// unbudgeted service's answer for the same Generation (no corpus is freed or
// written under a reader; -race), the retained bytes stay within the budget
// rule, and a narrowed pool is never served a shared corpus.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var reviewBuiltAt = regexp.MustCompile(`"built_at":"[^"]*"`)

func TestWalframesReviewBudgetedCorporaUnderParallelRecalls(t *testing.T) {
	ctx := context.Background()
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: engineTestServer(t).URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	for i := 0; i < 40; i++ {
		r, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("c-%d", i), Database: "main", Action: "save",
			Memory: seam.PalaceMemory{MemoryType: []string{"note", "fact"}[i%2], Subject: fmt.Sprintf("pokedex entry %d bulbasaur", i),
				Content: fmt.Sprintf("grass poison kanto #%03d seed", i), Keywords: []string{"pokedex", "kanto"}, Archived: i%5 == 0}})
		if err != nil {
			t.Fatal(err)
		}
		if i%3 == 0 {
			stateTestEmbed(t, store, fmt.Sprintf("ce-%d", i), r.Memory.ID)
		}
	}
	authority := NewAuthorityProjection(store, slog.New(slog.DiscardHandler))
	budgeted := NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority, log)
	budgeted.corpora.budget = 1 // every put keeps only the corpus it puts
	modes := []seam.RecallOptions{{Archive: "active"}, {Archive: "all"}, {Archive: "archived"},
		{Archive: "active", AuthorityIntent: "historical"}, {Archive: "all", AuthorityIntent: "historical"}}
	call := func(service *RecallService, c, i int) (string, error) {
		opts := modes[(c+i)%len(modes)]
		opts.Query, opts.Limit = fmt.Sprintf("bulbasaur grass kanto #%03d", (c*7+i)%40), 5
		page, err := service.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main", RecallOptions: opts})
		page.ObservedAt = ""
		raw, _ := json.Marshal(page)
		return reviewBuiltAt.ReplaceAllString(string(raw), `"built_at":"-"`), err
	}
	type answer struct {
		c, i int
		page string
	}
	answers := make(chan answer, 256)
	errs := make(chan error, 256)
	var wg sync.WaitGroup
	for c := 0; c < 8; c++ {
		wg.Add(1)
		go func(c int) {
			defer wg.Done()
			for i := 0; i < 8; i++ {
				page, err := call(budgeted, c, i)
				if err != nil {
					errs <- err
					continue
				}
				answers <- answer{c, i, page}
				budgeted.corpora.mu.Lock()
				retained, largest := budgeted.corpora.retainedLocked(), int64(0)
				for _, h := range budgeted.corpora.slots {
					largest = max(largest, h.bytes)
				}
				budgeted.corpora.mu.Unlock()
				if retained > max(largest, 1) {
					errs <- fmt.Errorf("retained %d bytes past max(budget, largest corpus %d)", retained, largest)
				}
			}
		}(c)
	}
	wg.Wait()
	close(answers)
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	fresh := NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority, slog.New(slog.DiscardHandler))
	n := 0
	for a := range answers {
		want, err := call(fresh, a.c, a.i)
		if err != nil {
			t.Fatal(err)
		}
		if a.page != want {
			at := 0
			for at < len(a.page) && at < len(want) && a.page[at] == want[at] {
				at++
			}
			from := max(at-300, 0)
			t.Fatalf("conversation %d call %d (mode %+v) answered differently from a fresh service at byte %d:\n got %s\nwant %s", a.c, a.i,
				modes[(a.c+a.i)%len(modes)], at, a.page[from:min(at+300, len(a.page))], want[from:min(at+300, len(want))])
		}
		n++
	}
	text := logs.String()
	t.Logf("%d parallel answers equal a fresh service's; evictions DEBUG=%d (in_use=true %d), WARN=%d, narrowed (memory_type) corpora retained: %v",
		n, strings.Count(text, "msg=recall_corpus_evicted"), strings.Count(text, "in_use=true"), strings.Count(text, "level=WARN"),
		strings.Contains(text, "recall_corpus_retained") && narrowedRetained(budgeted))
	if strings.Count(text, "level=WARN") != 1 {
		t.Fatalf("evicting in-use corpora should be one WARN per streak:\n%s", tail(text, 3000))
	}

	// Follow-up 3: in one operation's cache, an unfiltered pool and a pool
	// narrowed by memory type never answer for each other, in either order,
	// and the narrowed one is never retained.
	view, err := store.AcquireView(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()
	profile := seam.PalaceEmbeddingProfile{}
	plain := recallNormalized{Filter: RecallPoolFilter{Archive: "active"}, Intent: AuthorityIntentCurrent}
	narrow := recallNormalized{Filter: RecallPoolFilter{Archive: "active", MemoryType: "fact"}, Intent: AuthorityIntentCurrent}
	for _, order := range [][2]recallNormalized{{plain, narrow}, {narrow, plain}} {
		op := withRecallCorpusCache(ctx)
		first, _, err := budgeted.recallCorpusFor(op, view, order[0], profile, log)
		if err != nil {
			t.Fatal(err)
		}
		second, reused, err := budgeted.recallCorpusFor(op, view, order[1], profile, log)
		if err != nil {
			t.Fatal(err)
		}
		if first == second || len(first.pool) == len(second.pool) {
			t.Fatalf("filter %+v was answered with the corpus of %+v (reused %v, pools %d and %d)", order[1].Filter, order[0].Filter, reused, len(first.pool), len(second.pool))
		}
		for _, m := range map[bool]*recallCorpus{true: first, false: second}[order[0].Filter.MemoryType == "fact"].pool {
			if m.MemoryType != "fact" {
				t.Fatalf("the narrowed pool holds a %q memory", m.MemoryType)
			}
		}
		t.Logf("one operation, memory_type=%q first: pools %d then %d, second reused=%v (a plain pool may reuse the retained plain corpus)", order[0].Filter.MemoryType, len(first.pool), len(second.pool), reused)
	}
	if narrowedRetained(budgeted) {
		t.Fatal("a corpus built for a narrowed pool was retained")
	}
}

func narrowedRetained(s *RecallService) bool {
	s.corpora.mu.Lock()
	defer s.corpora.mu.Unlock()
	for _, h := range s.corpora.slots {
		if h.key.filter != (RecallPoolFilter{Archive: h.key.archive}) {
			return true
		}
	}
	return false
}
