//go:build !palacescale

package palace

// corpusinc_review2_equiv_test.go - runs the second reviewer's world
// (corpusinc_review2_world_test.go) over many seeds and delta floors: 0 (the
// product's 64), 1 and 3 (the overlay and delta limits are hit constantly),
// and 100000 (one overlay grows for the whole run). GORMLIN_CR2_SEEDS and
// GORMLIN_CR2_WRITES widen it.

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"testing"
)

func cr2Env(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 {
		return n
	}
	return def
}

func TestCorpusincReview2DerivedAnswersLikeARebuild(t *testing.T) {
	cr2Heavy(t)
	seeds, writes := cr2Env("GORMLIN_CR2_SEEDS", 2), cr2Env("GORMLIN_CR2_WRITES", 150)
	floors := []int{0, 1, 3, 100000}
	total := map[string]int{}
	decisions := map[string]int{}
	var warns []string
	for i := range seeds {
		seed := uint64(7001 + 13*i)
		floor := floors[i%len(floors)]
		t.Run(fmt.Sprintf("seed_%d_floor_%d", seed, floor), func(t *testing.T) {
			w := newCR2World(t, seed, floor)
			for _, db := range cr2DBs {
				for range 8 {
					w.save(db)
				}
			}
			w.run(writes)
			for k, v := range w.stats {
				total[k] += v
			}
			w.dec.mu.Lock()
			for k, v := range w.dec.counts {
				decisions[k] += v
			}
			warns = append(warns, w.dec.warns...)
			w.dec.mu.Unlock()
		})
	}
	for _, k := range slices.Sorted(maps.Keys(total)) {
		t.Logf("%s = %d", k, total[k])
	}
	for _, k := range slices.Sorted(maps.Keys(decisions)) {
		t.Logf("decision %s x%d", k, decisions[k])
	}
	for _, line := range warns {
		t.Logf("WARN+ from the long-lived service: %s", line)
	}
	if total["pages"] == 0 || total["corpora_overlaid"] == 0 {
		t.Fatalf("the world compared %d pages and %d overlaid corpora: nothing was derived", total["pages"], total["corpora_overlaid"])
	}
}

// cr2Heavy skips the second reviewer's long randomized checks unless
// GORMLIN_CR2=1: they load every CPU for tens of seconds, which starves
// timing-bound tests in packages running beside them.
func cr2Heavy(t *testing.T) {
	if os.Getenv("GORMLIN_CR2") != "1" {
		t.Skip("long randomized review check: set GORMLIN_CR2=1")
	}
}
