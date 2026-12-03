//go:build !palacescale

package palace

// recall_corpus_heap_test.go — what a derived corpus counts for the heap it
// owns beyond its shared base, next to the live heap that really costs
// (corpusinc review of 616fe42a8: the FieldStats overlay kept 12-34 times
// what overlayBytes() said, and the corpus kept its whole engine alive). The
// flat base, every memory version and the engine stay referenced throughout,
// so each difference is exactly what the measured part alone keeps. Measured
// as live heap after GC, so it runs only with GORMLIN_CR_HEAP=1 (no other
// test may allocate meanwhile: run it alone).

import (
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"strings"
	"testing"
)

// heapTestHeld is reachable from a global, so the compiler can neither drop
// the stores that release its parts nor let it die before they happen.
var heapTestHeld *recallCorpus

func TestDerivedCorpusCountsWhatItKeepsAlive(t *testing.T) {
	if os.Getenv("GORMLIN_CR_HEAP") != "1" {
		t.Skip("heap measurement: set GORMLIN_CR_HEAP=1 and run it alone")
	}
	for _, tc := range []struct {
		vocab, words int
	}{{len(crVocab), 300}, {len(crVocab), 1200}, {5000, 300}, {5000, 1200}} {
		t.Run(fmt.Sprintf("vocab_%d_words_%d", tc.vocab, tc.words), func(t *testing.T) {
			r := rand.New(rand.NewPCG(uint64(tc.vocab), uint64(tc.words)))
			word := func() string {
				if i := r.IntN(tc.vocab); i < len(crVocab) {
					return crVocab[i]
				} else {
					return fmt.Sprintf("w%d", i)
				}
			}
			text := func(n int) string {
				parts := make([]string, n)
				for i := range parts {
					parts[i] = word()
				}
				return strings.Join(parts, " ")
			}
			const memories, rewritten = 1530, 185 // the review's overlay limit case
			snap := &snapshotData{Memories: map[int64]*Memory{}, OutEdges: map[int64][]*Edge{}}
			pool := make([]Memory, memories)
			for i := range pool {
				pool[i] = Memory{ID: int64(i + 1), Subject: text(4), Content: text(tc.words), Keywords: []string{word(), word()}}
				snap.Memories[pool[i].ID] = &pool[i]
				if i%3 == 0 {
					snap.OutEdges[pool[i].ID] = []*Edge{{SourceID: pool[i].ID, TargetID: 1}, {SourceID: pool[i].ID, TargetID: 2}}
				}
			}
			base := &recallCorpus{stats: NewFieldStats(), anchors: NewAnchorIndex()}
			base.stats.Rebuild(pool)
			base.anchors.Rebuild(pool)
			next := make([]Memory, rewritten) // the new versions (a pool holds them)
			for i := range next {
				next[i] = Memory{ID: pool[i].ID, Subject: text(4), Content: text(tc.words), Keywords: []string{word()}}
			}
			heapTestHeld = &recallCorpus{stats: base.stats, anchors: base.anchors}
			held := heapTestHeld
			defer func() { heapTestHeld = nil }()
			for i := range next {
				changes := []recallDocChange{{id: next[i].ID, old: &pool[i], new: &next[i]}}
				held.stats, held.anchors = deriveFieldStats(held.stats, changes), deriveAnchorIndex(held.anchors, changes)
			}
			held.source = markEngine(snap)
			statsCounted, anchorsCounted, markCounted := held.stats.overlayBytes(), held.anchors.overlayBytes(), held.source.bytes()
			h0 := crLiveHeap()
			held.source = nil
			h1 := crLiveHeap()
			held.anchors = nil
			h2 := crLiveHeap()
			held.stats = nil
			h3 := crLiveHeap()
			runtime.KeepAlive(base)
			runtime.KeepAlive(snap)
			runtime.KeepAlive(next)
			check := func(part string, counted, live int64) {
				t.Logf("%s: counted %d bytes, live %d bytes (counted/live %.2f)", part, counted, live, float64(counted)/float64(max(live, 1)))
				// 2% below live is GC measurement noise (a few KB of runtime
				// allocations between two readings).
				if 100*counted < 98*live || 2*counted > 3*live {
					t.Errorf("%s counts %d bytes for %d live: outside [0.98, 1.5] times live", part, counted, live)
				}
			}
			check("FieldStats overlay", statsCounted, h2-h3)
			check("AnchorIndex overlay", anchorsCounted, h1-h2)
			// A mark's handles stay alive with the records they mark (the
			// engine here), so dropping the mark frees only its maps: the
			// count may exceed that by a handle per record.
			t.Logf("engine mark: counted %d bytes, live %d bytes beyond the engine's own handles", markCounted, h0-h1)
			if markCounted < h0-h1 {
				t.Errorf("the engine mark counts %d bytes for %d live", markCounted, h0-h1)
			}
		})
	}
}
