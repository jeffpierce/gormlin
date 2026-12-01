//go:build simceval

package palace

// simc_eval_burst_test.go — measurement harness, not part of the normal suite
// (build tag simceval). It copies a Palace snapshot directory
// (SIMC_EVAL_SRC) into a temporary directory, never opening the source, and
// runs a 60-write burst (one vector edit about every 130 ms, the shape the
// review of 8eb4d84e9 used) on SIMC_EVAL_DB while one goroutine issues
// current similarity reads, then reports read latency and the projection's
// WARN count. It uses only API present since aa1b7f218, so the same file runs
// against older trees for comparison.

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type simcEvalLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *simcEvalLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *simcEvalLog) count(parts ...string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, line := range bytes.Split(l.buf.Bytes(), []byte("\n")) {
		all := true
		for _, part := range parts {
			all = all && bytes.Contains(line, []byte(part))
		}
		if all {
			n++
		}
	}
	return n
}

func simcEvalCopy(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		in, err := os.Open(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out, err := os.Create(filepath.Join(dst, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(out, in)
		in.Close()
		if cerr := out.Close(); err != nil || cerr != nil {
			t.Fatal(err, cerr)
		}
	}
	return dst
}

func simcEvalCohort(store *Store, database string) SimilarityCohortReader {
	return func(ctx context.Context) (VectorCohort, error) {
		view, err := store.AcquireView(ctx, database)
		if err != nil {
			return VectorCohort{}, err
		}
		defer view.Release()
		stats, err := view.VectorCohorts(ctx)
		best := VectorCohortStat{}
		for _, s := range stats {
			if cohortComplete(s.Cohort) && s.Memories > best.Memories {
				best = s
			}
		}
		return best.Cohort, err
	}
}

// simcEvalVectorIDs lists live memories with a vector in cohort, ascending.
func simcEvalVectorIDs(t *testing.T, store *Store, database string, cohort VectorCohort) []int64 {
	view, err := store.AcquireView(context.Background(), database)
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()
	var ids []int64
	_ = view.EachVector(context.Background(), cohort, func(id int64, _ []float32, archived bool) bool {
		if !archived {
			ids = append(ids, id)
		}
		return true
	})
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// simcEvalCopyVector gives id the vector of from (same cohort tags), the way a
// content edit re-embedded into another topic would.
func simcEvalCopyVector(t *testing.T, store *Store, database string, id, from int64) {
	store.mu.Lock()
	defer store.mu.Unlock()
	engine, err := store.readExistingEngineLocked(database)
	if err != nil {
		t.Error(err)
		return
	}
	candidate := cloneSnapshot(engine)
	source, target := candidate.Memories[from], candidate.Memories[id]
	if source == nil || target == nil {
		return
	}
	updated := detached(*target)
	updated.Vector = append([]float32(nil), source.Vector...)
	updated.Vector[0] += 0.001
	candidate.Memories[id] = &updated
	store.engines[database] = candidate
	if err := store.saveSnapshotLocked(database); err != nil {
		t.Error(err)
	}
}

func TestSimcEvalBurst(t *testing.T) {
	src, database := os.Getenv("SIMC_EVAL_SRC"), os.Getenv("SIMC_EVAL_DB")
	if src == "" || database == "" {
		t.Skip("SIMC_EVAL_SRC and SIMC_EVAL_DB not set")
	}
	ctx := context.Background()
	logs := &simcEvalLog{}
	store, err := Open(ctx, simcEvalCopy(t, src), database, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cohortReader := simcEvalCohort(store, database)
	projection := NewSimilarityProjection(store, func(context.Context) (SimilarityPolicy, uint64, error) {
		return SimilarityPolicy{Threshold: 0.65, TopK: 10}, 1, nil
	}, cohortReader, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer projection.Close()
	service := NewSimilarityService(store, projection)
	cohort, _ := cohortReader(ctx)
	ids := simcEvalVectorIDs(t, store, database, cohort)
	if len(ids) < 130 {
		t.Fatalf("only %d vectors in %s", len(ids), database)
	}
	read := func() time.Duration {
		started := time.Now()
		if _, err := service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: database, MemoryID: ids[0],
			Limit: 10, Freshness: seam.PalaceSimilarityFreshnessCurrent}); err != nil {
			t.Errorf("read: %v", err)
		}
		return time.Since(started)
	}
	first := read()
	warnBefore := logs.count(`"msg":"palace similarity projection"`, `"level":"WARN"`)
	done := make(chan struct{})
	burstStart := time.Now()
	go func() {
		defer close(done)
		for i := 0; i < 60; i++ {
			simcEvalCopyVector(t, store, database, ids[1+i], ids[len(ids)-1-i])
			time.Sleep(130 * time.Millisecond)
		}
	}()
	var latencies []time.Duration
	for reading := true; reading; {
		select {
		case <-done:
			reading = false
		default:
			latencies = append(latencies, read())
		}
	}
	burst := time.Since(burstStart)
	time.Sleep(time.Second)
	after := read()
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	t.Logf("db=%s vectors=%d first_read_ms=%d burst_ms=%d reads=%d read_median_ms=%d read_max_ms=%d after_burst_read_ms=%d",
		database, len(ids), first.Milliseconds(), burst.Milliseconds(), len(latencies),
		latencies[len(latencies)/2].Milliseconds(), latencies[len(latencies)-1].Milliseconds(), after.Milliseconds())
	t.Logf("projection WARN during burst=%d superseded_debug=%d pending_info=%d incremental_ok=%d full_rebuilds=%d",
		logs.count(`"msg":"palace similarity projection"`, `"level":"WARN"`)-warnBefore,
		logs.count(`"msg":"palace similarity projection"`, `"outcome":"superseded"`),
		logs.count(`"msg":"palace similarity projection"`, `"outcome":"pending"`),
		logs.count(`"operation":"projection_incremental"`, `"outcome":"ok"`),
		logs.count(`"operation":"projection_rebuild"`, `"outcome":"ok"`))
}
