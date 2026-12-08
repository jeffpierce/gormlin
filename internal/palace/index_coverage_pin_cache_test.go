package palace

// index_coverage_pin_cache_test.go - the pinned-cohort cache (index_coverage_pin_cache.go)
// answers exactly what the walk it replaced answers, recomputes exactly when
// something it reads changed, and a repeated call with nothing changed walks
// nothing. Real embeds, index runs, a second database and an evicted engine go
// through the real Store; the reference is the old walk, copied below.

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// pinUncached is PinnedCohortFromStore as it was before the cache: one walk of
// every receipt of every loaded engine under the read lock.
func pinUncached(store *Store, model string) (VectorCohort, string) {
	var fromRun, fromReceipt pinnedCohortCandidate
	store.mu.RLock()
	for _, engine := range store.engines {
		if engine == nil {
			continue
		}
		for runID, run := range engine.IndexRuns {
			consider(&fromRun, run.Profile, model, runID, run.UpdatedAt, run.CreatedAt)
		}
		for commandID, receipt := range engine.EmbeddingReceipts {
			consider(&fromReceipt, receipt.Profile, model, commandID, receipt.SavedAt)
		}
	}
	store.mu.RUnlock()
	switch {
	case fromRun.found:
		return fromRun.cohort, PinnedCohortSourceIndexRun
	case fromReceipt.found:
		return fromReceipt.cohort, PinnedCohortSourceEmbedReceipt
	}
	return VectorCohort{Model: canonicalEmbeddingModel(model)}, PinnedCohortSourceConfigModel
}

// samePin fails the test unless the cached answer equals the uncached one for
// each model (the configured one, an alias of it, and a stranger).
func samePin(t *testing.T, store *Store, step string) (VectorCohort, string) {
	t.Helper()
	var first VectorCohort
	var firstSource string
	for i, model := range []string{dimsModel, "test-embed", "some-other-model"} {
		gotCohort, gotSource := PinnedCohortFromStore(store, model)
		wantCohort, wantSource := pinUncached(store, model)
		if gotCohort != wantCohort || gotSource != wantSource {
			t.Fatalf("%s, model %q: cached = %+v from %q, uncached = %+v from %q", step, model, gotCohort, gotSource, wantCohort, wantSource)
		}
		if i == 0 {
			first, firstSource = gotCohort, gotSource
		}
	}
	return first, firstSource
}

// noWalk fails unless call walks no engine of store.
func noWalk(t *testing.T, store *Store, step string, call func()) {
	t.Helper()
	if walked := walks(store, call); walked != 0 {
		t.Fatalf("%s walked %d engines; nothing it reads had changed", step, walked)
	}
}

// noWalkRepeat primes the configured model (samePin left another model's entry), then fails unless a repeat walks nothing.
func noWalkRepeat(t *testing.T, store *Store, step string) {
	t.Helper()
	PinnedCohortFromStore(store, dimsModel)
	noWalk(t, store, step, func() { PinnedCohortFromStore(store, dimsModel) })
}

// walks is how many of store's own engines call walked (not another test's Store).
func walks(store *Store, call func()) int64 {
	before := pinCacheOf(store).walks.Load()
	call()
	return pinCacheOf(store).walks.Load() - before
}

// pinOwnerIdle waits out owner's workers, whose embed could land between two calls.
func pinOwnerIdle(t *testing.T, owner *IndexService) {
	for start := time.Now(); time.Since(start) < 10*time.Second; time.Sleep(5 * time.Millisecond) {
		owner.mu.Lock()
		idle := len(owner.autoActive) == 0 && len(owner.active) == 0
		owner.mu.Unlock()
		if idle {
			return
		}
	}
	t.Fatal("index service did not go idle")
}

func TestPinnedCohortCacheEqualsTheWalkAcrossEveryChange(t *testing.T) {
	f := newDimsFixture(t, 3)
	store := f.store
	ctx := context.Background()

	samePin(t, store, "empty store")
	noWalkRepeat(t, store, "second call on an unchanged store")

	// An embed adds a receipt: the receipts map is a new map and is walked again.
	ids := f.seed(t, 0, 0)
	if n := walks(store, func() { samePin(t, store, "after seed") }); n == 0 {
		t.Fatal("a seed edit replaced the engine's maps and the cache did not walk it")
	}
	if _, err := store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: "pin-embed-1", Database: "main", MemoryID: ids[0]}); err != nil {
		t.Fatal(err)
	}
	cohort, source := samePin(t, store, "after an embed")
	if source != PinnedCohortSourceEmbedReceipt || cohort.Dimensions != 3 {
		t.Fatalf("after an embed resolved %+v from %q, want the receipt's 3 dimensions", cohort, source)
	}
	noWalkRepeat(t, store, "repeat after an embed")

	// A second embed: another receipt, another walk, the same pin.
	if _, err := store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: "pin-embed-2", Database: "main", MemoryID: ids[1]}); err != nil {
		t.Fatal(err)
	}
	samePin(t, store, "after a second embed")

	// An index run (profile learned) outranks receipts; the answer changes source.
	// Seed before the service exists: with it alive, the seed's save wakes an
	// automatic embed that can land after seed clears the vector, leaving the
	// "missing" run nothing to embed and so no profile to learn.
	f.seed(t, 0)
	owner := NewIndexService(ctx, store)
	defer owner.Close()
	started, err := owner.StartIndex(writerCtx(primeAgent), seam.PalaceIndexStart{CommandID: "pin-run-1", Database: "main", Mode: "missing"})
	if err != nil {
		t.Fatal(err)
	}
	waitIndexRunSettled(t, owner, started.RunID)
	pinOwnerIdle(t, owner)
	cohort, source = samePin(t, store, "after an index run")
	if source != PinnedCohortSourceIndexRun || cohort.Dimensions != 3 {
		t.Fatalf("after an index run resolved %+v from %q, want the run's 3 dimensions", cohort, source)
	}
	noWalkRepeat(t, store, "repeat after an index run")

	// A new database: it has no entry, so it is walked, and its embed is seen.
	store.mu.Lock()
	err = store.createLocked("second", "pin cache")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	second := saveMutation("pin-second")
	second.Database = "second"
	saved, err := store.MutateMemory(writerCtx(primeAgent), second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: "pin-embed-3", Database: "second", MemoryID: saved.Memory.ID}); err != nil {
		t.Fatal(err)
	}
	pinOwnerIdle(t, owner) // the save queued an automatic embed
	samePin(t, store, "with a second database")
	noWalkRepeat(t, store, "repeat with two databases")

	// An evicted engine contributes nothing, as before, and its entry is dropped.
	store.mu.Lock()
	delete(store.engines, "main")
	store.mu.Unlock()
	cohort, source = samePin(t, store, "main evicted")
	if source != PinnedCohortSourceEmbedReceipt || cohort.Dimensions != 3 {
		t.Fatalf("with main evicted resolved %+v from %q, want second's receipt", cohort, source)
	}
	cache := pinCacheOf(store)
	cache.mu.Lock()
	_, kept := cache.by["main"]
	cache.mu.Unlock()
	if kept {
		t.Fatal("an evicted engine's entry (and its maps) was kept")
	}
	store.mu.Lock()
	delete(store.engines, "second")
	store.mu.Unlock()
	if _, source := samePin(t, store, "all evicted"); source != PinnedCohortSourceConfigModel {
		t.Fatalf("with nothing loaded resolved from %q, want the model-only fallback", source)
	}
	// Reloaded from disk: new maps, walked again.
	if _, err := store.Get(ctx, "main", ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, source := samePin(t, store, "main reloaded"); source == PinnedCohortSourceConfigModel {
		t.Fatalf("main reloaded from disk resolved %q, want its recorded profile", source)
	}
}

func TestPinnedCohortCacheModelChangeWalksAgain(t *testing.T) {
	f := newDimsFixture(t, 3)
	ids := f.seed(t, 0)
	if _, err := f.store.EmbedMemory(context.Background(), seam.PalaceEmbedRequest{CommandID: "pin-m-1", Database: "main", MemoryID: ids[0]}); err != nil {
		t.Fatal(err)
	}
	if cohort, _ := PinnedCohortFromStore(f.store, dimsModel); cohort.Dimensions != 3 {
		t.Fatalf("configured model resolved %+v", cohort)
	}
	if n := walks(f.store, func() {
		if cohort, source := PinnedCohortFromStore(f.store, "another-model"); source != PinnedCohortSourceConfigModel || cohort.Dimensions != 0 {
			t.Errorf("another model resolved %+v from %q, want the model alone", cohort, source)
		}
	}); n != 1 {
		t.Fatalf("a model change walked %d engines, want 1", n)
	}
	cohort, source := PinnedCohortFromStore(f.store, dimsModel)
	if wantCohort, wantSource := pinUncached(f.store, dimsModel); cohort != wantCohort || source != wantSource {
		t.Fatalf("back on the configured model: %+v %q, want %+v %q", cohort, source, wantCohort, wantSource)
	}
}

// TestPinnedCohortCacheRacesEmbedsAndEdits runs embeds, engine-replacing edits
// and readers together (run under -race), then compares the settled answers.
func TestPinnedCohortCacheRacesEmbedsAndEdits(t *testing.T) {
	f := newDimsFixture(t, 3)
	ids := f.seed(t, make([]int, 24)...)
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				for _, model := range []string{dimsModel, "some-other-model"} {
					if cohort, _ := PinnedCohortFromStore(f.store, model); cohort.Model == "" {
						t.Error("a cached answer lost the model")
					}
				}
			}
		}()
	}
	var writers sync.WaitGroup
	for w := 0; w < 3; w++ {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for i := w; i < len(ids); i += 3 {
				if _, err := f.store.EmbedMemory(context.Background(), seam.PalaceEmbedRequest{
					CommandID: fmt.Sprintf("pin-race-%d", i), Database: "main", MemoryID: ids[i]}); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	writers.Add(1)
	go func() {
		defer writers.Done()
		for i := 0; i < 6; i++ {
			f.edit(t, func(engine *snapshotData) {
				engine.IndexRuns[fmt.Sprintf("pin-edit-%d", i)] = indexRun{RunID: fmt.Sprintf("pin-edit-%d", i), Database: "main",
					Profile:   seam.PalaceEmbeddingProfile{Model: dimsModel, InputScheme: embeddingInputScheme, Dimensions: 3 + i},
					CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
					Targets: map[int64]indexTarget{}, Issues: map[int64]indexIssue{}}
			})
			time.Sleep(time.Millisecond)
		}
	}()
	writers.Wait()
	close(stop)
	wg.Wait()
	cohort, source := samePin(t, f.store, "after the race")
	if source != PinnedCohortSourceIndexRun || cohort.Dimensions != 8 {
		t.Fatalf("after the race resolved %+v from %q, want the latest edit's run (8 dimensions)", cohort, source)
	}
}

// TestPinnedCohortCacheRepeatedCallCost reports the cost of a repeated call at a
// few thousand receipts, uncached against cached (go test -v to see it).
func TestPinnedCohortCacheRepeatedCallCost(t *testing.T) {
	receipts := map[string]semanticEmbeddingReceipt{}
	for i := 0; i < 5000; i++ {
		receipts[fmt.Sprintf("cmd-%d", i)] = semanticEmbeddingReceipt{CommandID: fmt.Sprintf("cmd-%d", i), MemoryID: int64(i), SavedAt: pinStamp(time.Duration(i) * time.Second),
			Profile: pinProfile("m", "", "scheme-v1", 384)}
	}
	store := pinStore(map[string]*snapshotData{"fixture": pinSnapshot(nil, receipts)})
	const calls, cachedCalls = 200, 20000
	started := time.Now()
	for i := 0; i < calls; i++ {
		pinUncached(store, "m")
	}
	uncached := time.Since(started)
	PinnedCohortFromStore(store, "m") // the one walk
	var cached time.Duration
	noWalk(t, store, "20000 repeats", func() {
		started = time.Now()
		for i := 0; i < cachedCalls; i++ {
			PinnedCohortFromStore(store, "m")
		}
		cached = time.Since(started)
	})
	t.Logf("5000 receipts: uncached %.1f us/call, cached %.2f us/call", float64(uncached.Nanoseconds())/1000/calls, float64(cached.Nanoseconds())/1000/cachedCalls)
}
