package palace

// recall_corpus_parallel_test.go — explicit recall now shares one retained
// corpus per Generation (gormlin_bugs:580), so concurrent recalls read the
// same FieldStats and AnchorIndex. Run under -race this guards
// gormlin_bugs:570 (FieldStats.ensure wrote on every read) and any later write
// into a shared corpus, while saves publish new Generations underneath.

import (
	"fmt"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestParallelRecallsShareTheirCorpusWithoutRacing(t *testing.T) {
	store, ctx := recallTestStore(t)
	store.mu.Lock()
	createErr := store.createLocked("second", "parallel recall test database")
	store.mu.Unlock()
	if createErr != nil {
		t.Fatal(createErr)
	}
	service := recallTestService(store)
	if _, err := service.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main",
		RecallOptions: seam.RecallOptions{Query: "rendering pipeline", Limit: 5}}); err != nil {
		t.Fatal(err)
	}
	if fp := service.Footprint("main"); fp.State != ProjectionReady || fp.Entries == 0 {
		t.Fatalf("an explicit recall retained no corpus: %+v", fp)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 4; i++ {
				options := seam.RecallOptions{Query: "rendering pipeline roadmap", Limit: 5}
				var err error
				if worker%2 == 0 {
					_, err = service.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main", RecallOptions: options})
				} else {
					_, err = service.RecallMany(ctx, seam.PalaceRecallManyRequest{Databases: []string{"main", "second"}, RecallOptions: options})
				}
				if err != nil {
					errs <- err
				}
			}
		}(worker)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 4; i++ {
			mutation := seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("parallel-%d", i), Database: "main", Action: "save",
				Memory: seam.PalaceMemory{MemoryType: "note", Subject: "rendering pipeline note", Content: fmt.Sprintf("pipeline note %d", i)}}
			if _, err := store.MutateMemory(ctx, mutation); err != nil {
				errs <- err
			}
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}
