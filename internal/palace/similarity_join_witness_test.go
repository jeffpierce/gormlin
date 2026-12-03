package palace

// similarity_join_witness_test.go - the simscale join's witness for Ruling 4
// (contracts/catalog/palace-similarity.v1.md) with the cheap re-derive kept:
// after a threshold raise a STAMPED read answers empty and repairs nothing; the
// next CURRENT read re-derives the lists from the kept raw ones (INFO
// mode=policy_rederived, no build) and what it publishes is exactly what a
// full all-pairs build under the new policy gives. Real temporary Store,
// clustered vectors so top-K and the threshold both cut.

import (
	"context"
	"math"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// simcClustered is a unit vector near center c (dims from the center).
func simcClustered(r *rand.Rand, center []float64, noise float64) []float32 {
	v := make([]float32, len(center))
	var norm float64
	for i, x := range center {
		x += noise * r.NormFloat64()
		v[i], norm = float32(x), norm+x*x
	}
	for i := range v {
		v[i] = float32(float64(v[i]) / math.Sqrt(norm))
	}
	return v
}

// simcLogLines returns the log lines that hold every one of subs.
func simcLogLines(f *simcFixture, subs ...string) []string {
	f.logs.mu.Lock()
	defer f.logs.mu.Unlock()
	var out []string
	for _, line := range strings.Split(f.logs.buf.String(), "\n") {
		all := line != ""
		for _, sub := range subs {
			all = all && strings.Contains(line, sub)
		}
		if all {
			out = append(out, line)
		}
	}
	return out
}

func TestSimilarityThresholdRaiseRederivesExactlyAFullBuild(t *testing.T) {
	const dims, clusters, perCluster = 16, 8, 15
	ctx := context.Background()
	f := newSimcFixture(t, dims) // threshold 0.65, top-K 10, revision 1
	r := rand.New(rand.NewSource(20261202))
	var ids []int64
	for c := 0; c < clusters; c++ {
		center := make([]float64, dims)
		for i := range center {
			center[i] = r.NormFloat64()
		}
		for m := 0; m < perCluster; m++ {
			ids = append(ids, f.add(t, "c"+string(rune('a'+c))+string(rune('a'+m)), simcClustered(r, center, 0.35)))
		}
	}
	first := ids[0]
	f.neighbors(t, first, 0) // a current read starts the background build
	simcWaitReady(t, f.projection, f.store)
	f.projection.mu.Lock()
	before := f.projection.built["main"].stats
	f.projection.mu.Unlock()
	builds := f.logs.count(`"outcome":"started"`)

	f.policy.Threshold, f.revision = 0.8, 2
	stamped, err := f.service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: first, Limit: 50})
	if err != nil || stamped.State != string(ProjectionEmpty) || len(stamped.Records) != 0 || stamped.Degradation != nil {
		t.Fatalf("stamped neighbors after the threshold raise = %q, %d records, %+v (%v), want empty", stamped.State, len(stamped.Records), stamped.Degradation, err)
	}
	stampedStats, err := f.service.SimilarityStats(ctx, seam.PalaceSimilarityStatsRequest{Database: "main"})
	if err != nil || stampedStats.State != string(ProjectionEmpty) {
		t.Fatalf("stamped stats after the threshold raise = %q (%v), want empty", stampedStats.State, err)
	}
	emptyLines := simcLogLines(f, `"outcome":"stamped_empty"`, `"cause":"policy_changed"`)
	if len(emptyLines) != 2 || len(simcLogLines(f, `"mode":"policy_rederived"`)) != 0 {
		t.Fatalf("stamped_empty lines = %d, want 2, and a stamped read re-derived nothing", len(emptyLines))
	}

	current := f.neighbors(t, first, 0)
	if current.State != string(ProjectionReady) || current.Policy.Threshold != 0.8 || current.ConfigRevision != 2 || current.Degradation != nil {
		t.Fatalf("current read after the threshold raise = %q under %+v rev %d, %+v, want ready under 0.8 at revision 2",
			current.State, current.Policy, current.ConfigRevision, current.Degradation)
	}
	rederived := simcLogLines(f, `"level":"INFO"`, `"operation":"projection_incremental"`, `"mode":"policy_rederived"`)
	if len(rederived) != 1 || f.logs.count(`"outcome":"started"`) != builds {
		t.Fatalf("INFO policy_rederived lines = %d (want 1); builds started %d -> %d (want none)", len(rederived), builds, f.logs.count(`"outcome":"started"`))
	}

	// The full all-pairs build under the new policy, on the same View.
	view, err := f.store.AcquireView(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()
	corpus, err := similarityCorpusMaintained(ctx, view, similarityTestCohort(dims))
	if err != nil {
		t.Fatal(err)
	}
	lists, err := similarityAllPairs(ctx, corpus, f.policy, similarityBuildWorkers(len(corpus.ids)), nil)
	if err != nil {
		t.Fatal(err)
	}
	full := similarityBuiltFromRaw(corpus, similarityRawByID(corpus, lists), f.policy)
	f.projection.mu.Lock()
	b := f.projection.built["main"]
	gotNeighbors, gotRaw, gotStats, gotDigest := b.neighbors, b.raw, b.stats, b.generation.Digest
	f.projection.mu.Unlock()
	if gotDigest != view.Generation().Digest {
		t.Fatal("the re-derived state is not at the full build's generation")
	}
	if !reflect.DeepEqual(gotNeighbors, full.neighbors) || !reflect.DeepEqual(gotRaw, full.raw) || gotStats != full.stats {
		t.Fatalf("re-derived state differs from the full all-pairs build: stats %+v vs %+v", gotStats, full.stats)
	}
	if before == full.stats || full.stats.Records == 0 {
		t.Fatalf("the threshold raise did not change the lists (stats %+v -> %+v): the comparison proves nothing", before, full.stats)
	}
	for _, id := range ids { // and through the wire, every source
		reply := f.neighbors(t, id, 0)
		if want := similarityWireRecords(full.neighbors[id]); !reflect.DeepEqual(reply.Records, want) {
			t.Fatalf("memory %d over the wire = %+v, full build %+v", id, reply.Records, want)
		}
	}
	t.Logf("memories %d; under 0.65 sources %d records %d; under 0.8 sources %d records %d reciprocal %d; "+
		"stamped neighbors %q, stamped stats %q, stamped_empty DEBUG lines %d; current read %q at rev %d; "+
		"%d neighbor lists and %d raw lists equal to the full all-pairs build; %d wire reads equal; builds started after the edit %d",
		len(ids), before.Sources, before.Records, full.stats.Sources, full.stats.Records, full.stats.Reciprocal,
		stamped.State, stampedStats.State, len(emptyLines), current.State, current.ConfigRevision,
		len(full.neighbors), len(full.raw), len(ids), f.logs.count(`"outcome":"started"`)-builds)
	t.Logf("INFO line: %s", rederived[0])
}
