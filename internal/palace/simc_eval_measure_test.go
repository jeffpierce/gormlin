//go:build simceval

package palace

// simc_eval_measure_test.go — measurement harness (build tag simceval), HEAD
// only. On a copy of SIMC_EVAL_SRC, for each database in SIMC_EVAL_DBS: three
// full rebuilds on a fresh projection, then 20 single-memory vector edits each
// landed by one incremental update (write hook stopped, so each update is
// timed alone), then the maintained lists are compared field by field with an
// independent full rebuild.

import (
	"context"
	"log/slog"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestSimcEvalMeasure(t *testing.T) {
	src, dbs := os.Getenv("SIMC_EVAL_SRC"), os.Getenv("SIMC_EVAL_DBS")
	if src == "" || dbs == "" {
		t.Skip("SIMC_EVAL_SRC and SIMC_EVAL_DBS not set")
	}
	ctx := context.Background()
	dir := simcEvalCopy(t, src)
	for _, database := range strings.Split(dbs, ",") {
		store, err := Open(ctx, dir, database, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		cohortReader := simcEvalCohort(store, database)
		policy := func(context.Context) (SimilarityPolicy, uint64, error) {
			return SimilarityPolicy{Threshold: 0.65, TopK: 10}, 1, nil
		}
		fresh := func() *SimilarityProjection {
			p := NewSimilarityProjection(store, policy, cohortReader, slog.New(slog.DiscardHandler))
			p.stopWrites()
			view, err := store.AcquireView(ctx, database)
			if err != nil {
				t.Fatal(err)
			}
			defer view.Release()
			if err := p.Rebuild(ctx, view); err != nil {
				t.Fatal(err)
			}
			return p
		}
		var full []int64
		for i := 0; i < 3; i++ {
			p := fresh()
			full = append(full, p.built[database].rebuildMillis)
			p.Close()
		}
		cohort, _ := cohortReader(ctx)
		ids := simcEvalVectorIDs(t, store, database, cohort)
		maintained := fresh()
		var incremental []time.Duration
		for i := 0; i < 20; i++ {
			simcEvalCopyVector(t, store, database, ids[1+i], ids[len(ids)-1-i])
			view, err := store.AcquireView(ctx, database)
			if err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			err = maintained.rebuildHeld(ctx, view, true)
			incremental = append(incremental, time.Since(started))
			view.Release()
			if err != nil {
				t.Fatal(err)
			}
		}
		check := fresh()
		got, want := maintained.built[database], check.built[database]
		equal := reflect.DeepEqual(got.neighbors, want.neighbors) && got.stats == want.stats
		sort.Slice(incremental, func(i, j int) bool { return incremental[i] < incremental[j] })
		t.Logf("db=%s live_vectors=%d sources=%d records=%d full_rebuild_ms=%v incremental_ms median=%d max=%d min=%d equal_to_full_rebuild=%v",
			database, len(ids), want.stats.Sources, want.stats.Records, full, incremental[10].Milliseconds(),
			incremental[19].Milliseconds(), incremental[0].Milliseconds(), equal)
		if !equal {
			t.Errorf("%s: maintained lists differ from a full rebuild", database)
		}
		maintained.Close()
		check.Close()
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
