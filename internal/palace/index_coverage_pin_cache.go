package palace

// index_coverage_pin_cache.go - PinnedCohortFromStore reads from a per-database
// cache instead of walking every receipt of every engine on every call
// (gormlin_bugs: harness at 30k, neighbors 7.9 ms with 4-6 ms of it the Store
// RLock held for that walk).
//
// THE KEY IS THE IDENTITY OF THE TWO MAPS THE WALK READS, not the engine. The
// walk reads exactly engine.IndexRuns and engine.EmbeddingReceipts. A published
// engine is immutable (engine_published.go) and a commit copies a map before its
// first write (engine_cow.go; every whole-snapshot path builds fresh maps), so a
// map that is already visible to a reader is never written again: the same map
// object always holds the same entries, and any change to either map is a new map
// object. Keying on the engine pointer would be exact too but wrongly coarse,
// because every commit (a plain save, a graph link) makes a new engine while still
// sharing both maps; keying on the maps keeps the entry through those commits.
//
// The entry holds the maps themselves, not their addresses, so the garbage
// collector cannot free one and hand its address to a different map (ABA): while
// an entry exists its maps are alive and an equal pointer is the same map. The
// cost is that each database's cache keeps one older generation of those two maps
// until the next call replaces it.
//
// A database that is not loaded has no entry (it is pruned on the next call, so
// an evicted or closed engine contributes nothing, as before); a new database has
// no entry, so it is walked. The model is part of the entry: a different model
// walks again.

import (
	"context"
	"log/slog"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"
	"weak"
)

// pinEntry is one database's contribution for one model, valid exactly while
// both maps are the ones it was computed from.
type pinEntry struct {
	model                string
	runs                 map[string]indexRun
	receipts             map[string]semanticEmbeddingReceipt
	fromRun, fromReceipt pinnedCohortCandidate
}

// pinCache is one Store's entries by database name.
type pinCache struct {
	mu sync.Mutex
	by map[string]*pinEntry
	// walks counts this Store's engine walks (cache misses). The package's tests
	// read it to prove a repeated call with nothing changed walks nothing; it is
	// per Store so another Store's background similarity rebuild cannot move it.
	walks atomic.Int64
}

var (
	pinCachesMu sync.Mutex
	pinCaches   = map[weak.Pointer[Store]]*pinCache{}
)

// pinCacheOf is the Store's cache. Held by weak pointer and dropped by a cleanup
// when the Store is collected, so the registry never keeps a Store (or the maps
// its entries hold) alive.
func pinCacheOf(store *Store) *pinCache {
	key := weak.Make(store)
	pinCachesMu.Lock()
	defer pinCachesMu.Unlock()
	if cache := pinCaches[key]; cache != nil {
		return cache
	}
	cache := &pinCache{by: map[string]*pinEntry{}}
	pinCaches[key] = cache
	runtime.AddCleanup(store, func(k weak.Pointer[Store]) {
		pinCachesMu.Lock()
		delete(pinCaches, k)
		pinCachesMu.Unlock()
	}, key)
	return cache
}

// sameOrBothNil is map identity where two nil maps are the same (both empty).
func sameOrBothNil[M ~map[K]V, K comparable, V any](a, b M) bool {
	return (a == nil && b == nil) || sameMap(a, b)
}

// pinSource is one loaded engine's two maps, taken under the Store lock.
type pinSource struct {
	database string
	runs     map[string]indexRun
	receipts map[string]semanticEmbeddingReceipt
}

// pinSources takes the maps of every loaded engine in name order, holding the
// Store read lock only for that copy of two map headers per engine. Walking them
// afterwards needs no lock: published maps are never written (see above).
func pinSources(store *Store) []pinSource {
	store.mu.RLock()
	sources := make([]pinSource, 0, len(store.engines))
	for database, engine := range store.engines {
		if engine != nil {
			sources = append(sources, pinSource{database, engine.IndexRuns, engine.EmbeddingReceipts})
		}
	}
	store.mu.RUnlock()
	sort.Slice(sources, func(i, j int) bool { return sources[i].database < sources[j].database })
	return sources
}

// pinCohortCached is the uncached walk's answer for the engines the Store holds
// now, recomputing only the databases whose maps or model changed.
func pinCohortCached(store *Store, model string) (fromRun, fromReceipt pinnedCohortCandidate) {
	sources := pinSources(store)
	cache := pinCacheOf(store)
	live := make(map[string]struct{}, len(sources))
	for _, source := range sources {
		live[source.database] = struct{}{}
		entry := cache.lookup(store, source, model)
		if fromRun.better(entry.fromRun) {
			fromRun = entry.fromRun
		}
		if fromReceipt.better(entry.fromReceipt) {
			fromReceipt = entry.fromReceipt
		}
	}
	cache.prune(live)
	return fromRun, fromReceipt
}

// lookup returns source's entry for model, walking and storing it on a miss.
func (c *pinCache) lookup(store *Store, source pinSource, model string) *pinEntry {
	c.mu.Lock()
	entry := c.by[source.database]
	c.mu.Unlock()
	cause := "first_walk"
	if entry != nil {
		switch {
		case entry.model != model:
			cause = "model_changed"
		case !sameOrBothNil(entry.runs, source.runs):
			cause = "index_runs_changed"
		case !sameOrBothNil(entry.receipts, source.receipts):
			cause = "embedding_receipts_changed"
		default:
			return entry
		}
	}
	started := time.Now()
	entry = walkPinEntry(source, model)
	c.walks.Add(1)
	if store.log != nil && store.log.Enabled(context.Background(), slog.LevelDebug) {
		store.log.Debug("palace pinned cohort walk", "module", "palace", "database", source.database, "cause", cause,
			"index_runs", len(source.runs), "embedding_receipts", len(source.receipts),
			"pin_run_found", entry.fromRun.found, "pin_receipt_found", entry.fromReceipt.found,
			"walk_ms", float64(time.Since(started).Microseconds())/1000)
	}
	c.mu.Lock()
	c.by[source.database] = entry
	c.mu.Unlock()
	return entry
}

// prune drops entries for databases no longer loaded.
func (c *pinCache) prune(live map[string]struct{}) {
	c.mu.Lock()
	for database := range c.by {
		if _, ok := live[database]; !ok {
			delete(c.by, database)
		}
	}
	c.mu.Unlock()
}

// walkPinEntry is the walk PinnedCohortFromStore always did, over one engine.
func walkPinEntry(source pinSource, model string) *pinEntry {
	entry := &pinEntry{model: model, runs: source.runs, receipts: source.receipts}
	for runID, run := range source.runs {
		consider(&entry.fromRun, run.Profile, model, runID, run.UpdatedAt, run.CreatedAt)
	}
	for commandID, receipt := range source.receipts {
		consider(&entry.fromReceipt, receipt.Profile, model, commandID, receipt.SavedAt)
	}
	return entry
}
