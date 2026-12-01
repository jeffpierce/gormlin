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

// measuredCorpusHeap is the live heap a corpus adds over memories that are
// already allocated: the bytes the footprint must report.
func measuredCorpusHeap(memories []Memory) (int64, *recallCorpus) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	corpus := buildFootprintCorpus(memories)
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(memories)
	return int64(after.HeapAlloc) - int64(before.HeapAlloc), corpus
}

// c25eb8ffe reported 3.6 MB for corpora that held ~56 MB (w2rank_review2 R5):
// the footprint counted memory text, not the maps the corpus builds. The
// derived size must now land near a measured heap delta.
func TestRecallCorpusFootprintMatchesMeasuredHeap(t *testing.T) {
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
		memories[i] = Memory{ID: int64(i + 1), MemoryType: "note", Subject: strings.Join(words[:8], " "),
			Content: strings.Join(words, " ") + fmt.Sprintf(" see notes:%d and runRecall_%d", i, i%50),
			Keywords: []string{words[0], words[1]}}
	}
	measured, corpus := measuredCorpusHeap(memories)
	derived := measureRecallCorpus(corpus).owned
	t.Logf("measured %d bytes, derived %d bytes (%.2fx)", measured, derived, float64(derived)/float64(measured))
	if measured <= 0 || float64(derived) < 0.75*float64(measured) || float64(derived) > 1.33*float64(measured) {
		t.Fatalf("derived footprint %d bytes is not within 0.75x-1.33x of the measured %d bytes", derived, measured)
	}
}

// With GORMLIN_FOOTPRINT_SNAPSHOT set to a Palace snapshot directory, the
// same comparison runs over a COPY of every database in it.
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
	ctx := context.Background()
	store, err := Open(ctx, dir, "prime", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	var totalMeasured, totalDerived int64
	for _, database := range strings.Split(os.Getenv("GORMLIN_FOOTPRINT_DATABASES"), ",") {
		view, err := store.AcquireView(ctx, database)
		if err != nil {
			t.Fatalf("%s: %v", database, err)
		}
		var memories []Memory
		_ = view.EachMemory(ctx, func(m Memory) bool {
			if !m.IsArchived {
				memories = append(memories, m)
			}
			return true
		})
		measured, corpus := measuredCorpusHeap(memories)
		size := measureRecallCorpus(corpus)
		view.Release()
		totalMeasured, totalDerived = totalMeasured+measured, totalDerived+size.owned
		t.Logf("%s: %d memories, measured %d bytes, derived %d bytes, shared text %d bytes", database, len(memories), measured, size.owned, size.sharedText)
	}
	t.Logf("total: measured %d bytes, derived %d bytes (%.2fx)", totalMeasured, totalDerived, float64(totalDerived)/float64(max(1, totalMeasured)))
}
