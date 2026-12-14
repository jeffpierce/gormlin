package palace

// engine_review_parallel_test.go — Prime's steer B (gormlin_bugs:570): many
// "conversations" recall and whiff in parallel over one Store, in every archive
// mode and authority intent, sharing retained corpora, while saves and embeds
// publish new Generations underneath. Under -race any write into a shared
// corpus (FieldStats, AnchorIndex, pool) or into a published engine is a race.

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReviewParallelConversationsRecallAndWhiffWithoutRacing(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	store, err := Open(ctx, t.TempDir(), "main", log)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: engineTestServer(t).URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	store.mu.Lock()
	err = store.createLocked("second", "review")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{}
	for i := 0; i < 12; i++ {
		db := []string{"main", "second"}[i%2]
		r, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("p-seed-%d", i), Database: db, Action: "save",
			Memory: seam.PalaceMemory{MemoryType: "note", Subject: fmt.Sprintf("pokedex entry %d bulbasaur", i), Content: fmt.Sprintf("grass poison kanto #%03d seed", i),
				Keywords: []string{"pokedex", "kanto"}, Archived: i%5 == 0}})
		if err != nil {
			t.Fatal(err)
		}
		if db == "main" {
			ids = append(ids, r.Memory.ID)
		}
	}
	authority := NewAuthorityProjection(store, log)
	recall := NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority, log)
	whiff := NewWhiffPipeline(WhiffPipelineConfig{Recall: recall, Source: store, Databases: []string{"main", "second"}, Embedder: NewStoreWhiffEmbedder(store), Log: log})
	modes := []seam.RecallOptions{{Archive: "active"}, {Archive: "all"}, {Archive: "archived"}, {Archive: "active", AuthorityIntent: "historical"}, {Archive: "all", AuthorityIntent: "historical"}}
	errs := make(chan error, 256)
	var wg sync.WaitGroup
	for conversation := 0; conversation < 8; conversation++ {
		wg.Add(1)
		go func(c int) {
			defer wg.Done()
			for i := 0; i < 6; i++ {
				opts := modes[(c+i)%len(modes)]
				opts.Query, opts.Limit = fmt.Sprintf("bulbasaur grass kanto #%03d", (c*7+i)%12), 5
				var err error
				switch (c + i) % 3 {
				case 0:
					_, err = recall.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main", RecallOptions: opts})
				case 1:
					_, err = recall.RecallMany(ctx, seam.PalaceRecallManyRequest{Databases: []string{"main", "second"}, RecallOptions: opts})
				default:
					_, err = whiff.Whiff(ctx, "what does the pokedex say about "+opts.Query)
				}
				if err != nil {
					errs <- fmt.Errorf("conversation %d call %d: %w", c, i, err)
				}
			}
		}(conversation)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i, id := range ids {
			if _, err := store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: fmt.Sprintf("p-embed-%d", i), Database: "main", MemoryID: id}); err != nil {
				errs <- err
			}
			if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("p-save-%d", i), Database: "main", Action: "save",
				Memory: seam.PalaceMemory{MemoryType: "note", Subject: fmt.Sprintf("new bulbasaur note %d", i), Content: "grass kanto seed"}}); err != nil {
				errs <- err
			}
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	recall.corpora.mu.Lock()
	t.Logf("retained corpus slots after the parallel run: %d", len(recall.corpora.slots))
	recall.corpora.mu.Unlock()
}
