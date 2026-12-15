package palace

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// buildFootprintCorpus is buildRecallCorpus's pool, statistics and anchor
// index over memories, without claims or coverage.
func buildFootprintCorpus(memories []Memory) *recallCorpus {
	pool := make(map[int64]Memory, len(memories))
	for _, memory := range memories {
		pool[memory.ID] = memory
	}
	corpus := &recallCorpus{pool: pool, stats: NewFieldStats(), anchors: NewAnchorIndex()}
	corpus.stats.Rebuild(memories)
	corpus.anchors.Rebuild(memories)
	return corpus
}

// heapAlloc is the live heap after a full collection.
func heapAlloc() int64 {
	var stats runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&stats)
	return int64(stats.HeapAlloc)
}

// freedByDropping is the heap freed when drop releases the last reference to
// what was retained: the bytes a footprint must report.
func freedByDropping(drop func()) int64 {
	held := heapAlloc()
	drop()
	return held - heapAlloc()
}

// syntheticFootprintMemories are memories that own their text, keywords and
// vectors, as gob-decoded snapshot memories do.
func syntheticFootprintMemories() []Memory {
	rng := rand.New(rand.NewSource(7))
	vocabulary := make([]string, 6000)
	for i := range vocabulary {
		vocabulary[i] = fmt.Sprintf("w%sx%d", strings.Repeat("o", rng.Intn(6)), i)
	}
	memories := make([]Memory, 1200)
	for i := range memories {
		words := make([]string, 120+rng.Intn(200))
		for j := range words {
			words[j] = vocabulary[int(rng.ExpFloat64()*900)%len(vocabulary)]
		}
		vector := make([]float32, 384)
		for j := range vector {
			vector[j] = rng.Float32()
		}
		memories[i] = Memory{ID: int64(i + 1), MemoryType: strings.Clone("note"), Subject: strings.Join(words[:8], " "),
			Content:  strings.Join(words, " ") + fmt.Sprintf(" see notes:%d and runRecall_%d", i, i%50),
			Keywords: []string{strings.Clone(words[0]), strings.Clone(words[1])}, Vector: vector}
	}
	return memories
}

// w2fix review D2: production frees 59.0 MB when six retained corpora drop,
// and 8827a87e5's footprint said 48.5 MB (0.82x) because it left out the pool's
// text and vectors, which the corpus alone keeps alive once the View is
// released. Its test kept the memories alive itself, so it never saw that.
// The corpus is built here from memories nothing else holds, and the derived
// size must match the heap freed when the corpus drops.
func TestRecallCorpusFootprintMatchesFreedHeap(t *testing.T) {
	corpus := buildFootprintCorpus(syntheticFootprintMemories())
	size := measureRecallCorpus(corpus)
	freed := freedByDropping(func() { corpus = nil })
	ratio := float64(size.owned) / float64(max(1, freed))
	t.Logf("freed %d bytes, derived %d bytes (text %d, vectors %d) = %.3fx", freed, size.owned, size.text, size.vectors, ratio)
	if freed <= 0 || ratio < 0.9 || ratio > 1.1 {
		t.Fatalf("derived footprint %d bytes is not within 0.9x-1.1x of the %d bytes freed", size.owned, freed)
	}
}

// With GORMLIN_FOOTPRINT_SNAPSHOT set to a Palace snapshot directory and
// GORMLIN_FOOTPRINT_DATABASES to a comma list, a COPY of the snapshot is
// recalled over the way the whiff does (RecallMany with the retain cache), and
// Footprint is compared with the heap freed when the retained corpora drop.
func TestRecallCorpusFootprintOnSnapshot(t *testing.T) {
	src := os.Getenv("GORMLIN_FOOTPRINT_SNAPSHOT")
	if src == "" {
		t.Skip("GORMLIN_FOOTPRINT_SNAPSHOT not set")
	}
	dir := t.TempDir()
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			data, err := os.ReadFile(filepath.Join(src, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, entry.Name()), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := Open(context.Background(), dir, "prime", discard)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	databases := strings.Split(os.Getenv("GORMLIN_FOOTPRINT_DATABASES"), ",")
	recall := NewRecallService(store, nil, nil, nil, discard)
	if _, err := recall.RecallMany(withRecallCorpusCache(context.Background()), seam.PalaceRecallManyRequest{
		Databases: databases, RecallOptions: seam.RecallOptions{Query: "palace whiff handoff", Limit: 20}}); err != nil {
		t.Fatal(err)
	}
	var reported int64
	for _, database := range databases {
		footprint := recall.Footprint(database)
		reported += footprint.ApproxBytes
		t.Logf("%s: %d memories, footprint %d bytes", database, footprint.Entries, footprint.ApproxBytes)
	}
	freed := freedByDropping(func() {
		recall.corpora.mu.Lock()
		recall.corpora.slots = nil
		recall.corpora.mu.Unlock()
	})
	t.Logf("total: freed %d bytes, footprint %d bytes (%.3fx)", freed, reported, float64(reported)/float64(max(1, freed)))
	if freed <= 0 || float64(reported) < 0.9*float64(freed) || float64(reported) > 1.1*float64(freed) {
		t.Fatalf("footprint %d bytes is not within 0.9x-1.1x of the %d bytes freed", reported, freed)
	}
}
