//go:build !palacescale

package palace

// corpusinc_review_equiv_test.go — corpusinc_review (gormlin_bugs:580): over
// long random runs of real writes (corpusinc_review_ops_test.go), every
// recall the long-lived service answers equals a brand new service's full
// rebuild over the same ViewSet (corpusinc_review_check_test.go). Seeds 101+
// on their own PCG stream (the builder's are 1..18 on stream 580). The delta
// floor varies per seed: the default (64), tiny floors that force
// delta_too_large and overlay_limit, and a huge one that never rebuilds, so
// overlays chain over hundreds of generations. Odd seeds also run the
// automatic embedder (IndexService), so vectors land from another goroutine.
// GORMLIN_CR_SEEDS and GORMLIN_CR_STEPS lengthen the run.

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var crSeedFloors = []int{0, 1, 3, 100000, 0, 2, 100000, 0, 5, 1, 100000, 0}

func crEnvInt(name string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 {
		return n
	}
	return fallback
}

func TestCorpusincReviewDerivedEqualsFreshRebuildOverLongRandomRuns(t *testing.T) {
	seeds, steps := crEnvInt("GORMLIN_CR_SEEDS", 6), crEnvInt("GORMLIN_CR_STEPS", 160) // the review ran 12x240 and 48x400
	if testing.Short() {
		seeds, steps = 3, 60
	}
	totals := map[string]int{}
	for i := range seeds {
		seed := uint64(101 + i)
		floor := crSeedFloors[i%len(crSeedFloors)]
		t.Run(fmt.Sprintf("seed%d_floor%d", seed, floor), func(t *testing.T) {
			w := newCRWorld(t, seed, floor, seed%2 == 1)
			for range 24 {
				w.saveNew("main")
			}
			for range 14 {
				w.saveNew("pokedex")
			}
			w.check("seeded")
			for step := range steps {
				what := w.write()
				if w.r.IntN(10) < 6 {
					w.check(fmt.Sprintf("step %d after %s", step, what))
				}
			}
			w.check("final")
			counts, _ := w.log.snapshot()
			for k, v := range counts {
				totals[k] += v
			}
			for k, v := range w.counts {
				totals[k] += v
			}
			t.Logf("memories main=%d pokedex=%d checks=%d %s", len(w.ids["main"]), len(w.ids["pokedex"]), w.checks, crCounts(counts))
		})
	}
	t.Logf("TOTAL over %d seeds x %d writes: %s", seeds, steps, crCounts(totals))
	for _, want := range []string{"recall corpus derived", "recall corpus reused", "recall corpus rebuilt cause=no_retained_corpus",
		"recall corpus rebuilt cause=delta_too_large", "recall corpus rebuilt cause=overlay_limit", "older_views", "touch", "config"} {
		if totals[want] == 0 && !testing.Short() {
			t.Errorf("no %q over every seed: the run did not reach it", want)
		}
	}
	for k := range totals {
		if strings.HasPrefix(k, "recall corpus rebuilt level=") && k != "recall corpus rebuilt level=INFO" ||
			strings.HasPrefix(k, "recall corpus derived level=") && k != "recall corpus derived level=DEBUG" ||
			strings.HasPrefix(k, "recall corpus reused level=") && k != "recall corpus reused level=DEBUG" {
			t.Errorf("corpus decision at an unexpected level: %s", k)
		}
	}
}

func crCounts(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "\n  %s: %d", k, m[k])
	}
	return b.String()
}
