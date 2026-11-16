package palace

// similarity_projection_test.go — targeted regression support for the
// similarity leaf's Gormlin-native Rebuild/Stamp/Footprint/Discard and the
// SimilarityService freshness handling, against a real Store fixture (the
// pattern in projection_seam_test.go: Open a temporary store, mutate memories
// through it, AcquireView). It is not the witness; that runs against the real operator surface with a live
// embedder. Vectors are written directly onto the snapshot the same way
// semantic_embed.go's EmbedMemory persists one (cloneSnapshot, detached,
// saveSnapshotLocked), so these cases exercise the real disk-backed View
// without a live Ollama endpoint — a SimilarityCohortReader is injected with
// the exact cohort those vectors were stamped under, standing in for the
// pinned embedding profile capture.

import (
	"context"
	"log/slog"
	"math"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	similarityTestModel       = "test-model"
	similarityTestInputScheme = "subject+content-v2"
	similarityTestDigest      = "deadbeef"
)

func similarityTestCohort(dimensions int) VectorCohort {
	return VectorCohort{Model: similarityTestModel, InputScheme: similarityTestInputScheme, ModelDigest: similarityTestDigest, Dimensions: dimensions}
}

func similarityTestCohortReader(dimensions int) SimilarityCohortReader {
	cohort := similarityTestCohort(dimensions)
	return func(context.Context) (VectorCohort, error) { return cohort, nil }
}

// similarityTestOpenStore opens a temporary Store and closes it before the
// directory is removed: a built projection holds a locked session directory
// under the Store root until the Store or the projection is closed.
func similarityTestOpenStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(context.Background(), t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return store
}

// similarityTestSaveMemory creates one memory through the ordinary mutation
// path, matching every other Palace regression test's fixture setup.
func similarityTestSaveMemory(t *testing.T, store *Store, database, commandID, subject string) int64 {
	t.Helper()
	receipt, err := store.MutateMemory(context.Background(), seam.PalaceMemoryMutation{
		CommandID: commandID, Database: database, Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: subject + " content"},
	})
	if err != nil {
		t.Fatalf("save memory %s: %v", commandID, err)
	}
	return receipt.Memory.ID
}

// similarityTestSetVector writes vector directly onto the durable snapshot
// under the given cohort, the same clone/detach/save sequence
// semantic_embed.go's EmbedMemory uses to persist one — this leaf's own tests
// need vectors on disk without a live embedding provider.
func similarityTestSetVector(t *testing.T, store *Store, database string, id int64, vector []float32) {
	t.Helper()
	store.mu.Lock()
	defer store.mu.Unlock()
	engine, err := store.readExistingEngineLocked(database)
	if err != nil {
		t.Fatalf("read engine %s: %v", database, err)
	}
	candidate := cloneSnapshot(engine)
	stored := candidate.Memories[id]
	if stored == nil {
		t.Fatalf("memory %d not found in %s", id, database)
	}
	updated := detached(*stored)
	updated.Vector = append([]float32(nil), vector...)
	updated.EmbedModel = similarityTestModel
	updated.EmbedModelVersion = similarityTestInputScheme
	updated.EmbedModelDigest = similarityTestDigest
	candidate.Memories[id] = &updated
	store.engines[database] = candidate
	if err := store.saveSnapshotLocked(database); err != nil {
		t.Fatalf("save snapshot %s: %v", database, err)
	}
}

// similarityTestNormalize returns a 2-D unit vector whose cosine similarity
// to (1,0) is exactly sim, mirroring the earlier contract gate's helper.
func similarityTestNormalizeVec(sim float64) []float32 {
	return []float32{float32(sim), float32(math.Sqrt(1 - sim*sim))}
}

func similarityTestRebuild(t *testing.T, projection *SimilarityProjection, store *Store, database string) {
	t.Helper()
	view, err := store.AcquireView(context.Background(), database)
	if err != nil {
		t.Fatalf("AcquireView: %v", err)
	}
	defer view.Release()
	if err := projection.Rebuild(context.Background(), view); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
}

func TestSimilarityProjectionRebuildRanksMarginsAndReciprocal(t *testing.T) {
	store := similarityTestOpenStore(t)
	anchor := similarityTestSaveMemory(t, store, "main", "save-anchor", "anchor")
	close95 := similarityTestSaveMemory(t, store, "main", "save-close", "close neighbour")
	farther72 := similarityTestSaveMemory(t, store, "main", "save-farther", "farther neighbour")
	unrelated := similarityTestSaveMemory(t, store, "main", "save-unrelated", "unrelated")

	similarityTestSetVector(t, store, "main", anchor, []float32{1, 0})
	similarityTestSetVector(t, store, "main", close95, similarityTestNormalizeVec(0.95))
	similarityTestSetVector(t, store, "main", farther72, similarityTestNormalizeVec(0.72))
	similarityTestSetVector(t, store, "main", unrelated, []float32{0, 1})

	projection := NewSimilarityProjection(store, func(context.Context) (SimilarityPolicy, uint64, error) {
		return SimilarityPolicy{Threshold: 0.60, TopK: 10}, 7, nil
	}, similarityTestCohortReader(2), slog.Default())

	similarityTestRebuild(t, projection, store, "main")

	generation, state, builtUnder := projection.Stamp("main")
	if state != ProjectionReady {
		t.Fatalf("state = %s, want ready", state)
	}
	if builtUnder.ConfigRevision != 7 || builtUnder.Cohort != similarityTestCohort(2) {
		t.Fatalf("builtUnder = %+v, want config revision 7 and the test cohort", builtUnder)
	}
	if generation.Sequence == 0 {
		t.Fatal("built generation is zero-valued")
	}

	records, stamp, ok := projection.readNeighborhood("main", anchor, SimilarityQueryOptions{})
	if !ok {
		t.Fatal("readNeighborhood: database not built")
	}
	if stamp.state != ProjectionReady {
		t.Fatalf("stamp.state = %s, want ready", stamp.state)
	}
	if len(records) != 2 {
		t.Fatalf("anchor neighborhood = %#v, want 2 admitted records (unrelated is below threshold)", records)
	}
	if records[0].Target != close95 || records[0].Rank != 1 {
		t.Fatalf("records[0] = %+v, want the 0.95 neighbour ranked 1", records[0])
	}
	if records[1].Target != farther72 || records[1].Rank != 2 {
		t.Fatalf("records[1] = %+v, want the 0.72 neighbour ranked 2", records[1])
	}
	if !records[0].Reciprocal {
		t.Fatalf("records[0] = %+v, want reciprocal (anchor is close95's only neighbour above threshold)", records[0])
	}
	if math.Abs(records[0].Score-0.95) > 1e-6 {
		t.Errorf("records[0].Score = %.6f, want 0.95", records[0].Score)
	}

	_ = unrelated
	footprint := projection.Footprint("main")
	if footprint.State != ProjectionReady || footprint.Entries == 0 {
		t.Fatalf("footprint = %+v, want ready with nonzero entries", footprint)
	}
	if footprint.BuiltAt == "" {
		t.Fatal("footprint.BuiltAt is empty")
	}

	stats, statsStamp, ok := projection.readStats("main")
	if !ok || statsStamp.state != ProjectionReady {
		t.Fatalf("readStats = %+v, %+v, %v", stats, statsStamp, ok)
	}
	if stats.Sources == 0 || stats.Records == 0 {
		t.Fatalf("stats = %+v, want nonzero sources and records", stats)
	}
}

func TestSimilarityProjectionStaleAfterMutationThenRebuild(t *testing.T) {
	ctx := context.Background()
	store := similarityTestOpenStore(t)
	a := similarityTestSaveMemory(t, store, "main", "save-a", "a")
	b := similarityTestSaveMemory(t, store, "main", "save-b", "b")
	similarityTestSetVector(t, store, "main", a, []float32{1, 0})
	similarityTestSetVector(t, store, "main", b, similarityTestNormalizeVec(0.9))

	projection := NewSimilarityProjection(store, nil, similarityTestCohortReader(2), slog.Default())
	similarityTestRebuild(t, projection, store, "main")
	first, state, _ := projection.Stamp("main")
	if state != ProjectionReady {
		t.Fatalf("state = %s, want ready", state)
	}

	// An unrelated mutation advances the Store's Generation without this
	// leaf rebuilding: the service's pull-based freshness check must catch it.
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "save-c", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "c", Content: "content"}}); err != nil {
		t.Fatal(err)
	}

	service := NewSimilarityService(store, projection)
	statsReply, err := service.SimilarityStats(ctx, seam.PalaceSimilarityStatsRequest{Database: "main", Freshness: seam.PalaceSimilarityFreshnessStamped})
	if err != nil {
		t.Fatalf("stamped stats: %v", err)
	}
	if statsReply.State != string(ProjectionStale) {
		t.Fatalf("stamped stats after unrelated mutation = %+v, want state stale (still serving the old, honestly-labeled stamp)", statsReply)
	}
	if statsReply.Generation.Sequence != first.Sequence {
		t.Fatalf("stamped stats generation = %+v, want the original built generation %+v", statsReply.Generation, first)
	}

	// freshness=current must rebuild to the new Generation before answering.
	currentReply, err := service.SimilarityStats(ctx, seam.PalaceSimilarityStatsRequest{Database: "main", Freshness: seam.PalaceSimilarityFreshnessCurrent})
	if err != nil {
		t.Fatalf("current stats: %v", err)
	}
	if currentReply.State != string(ProjectionReady) {
		t.Fatalf("current stats = %+v, want state ready after rebuild", currentReply)
	}
	if currentReply.Generation.Sequence == first.Sequence {
		t.Fatalf("current stats did not advance past the original generation %+v", first)
	}
}

func TestSimilarityProjectionDiscard(t *testing.T) {
	store := similarityTestOpenStore(t)
	a := similarityTestSaveMemory(t, store, "main", "save-a", "a")
	b := similarityTestSaveMemory(t, store, "main", "save-b", "b")
	similarityTestSetVector(t, store, "main", a, []float32{1, 0})
	similarityTestSetVector(t, store, "main", b, similarityTestNormalizeVec(0.9))

	projection := NewSimilarityProjection(store, nil, similarityTestCohortReader(2), slog.Default())
	similarityTestRebuild(t, projection, store, "main")
	if _, state, _ := projection.Stamp("main"); state != ProjectionReady {
		t.Fatalf("state before discard = %s, want ready", state)
	}
	projection.Discard("main")
	if _, state, _ := projection.Stamp("main"); state != ProjectionEmpty {
		t.Fatalf("state after discard = %s, want empty", state)
	}
	if _, _, ok := projection.readNeighborhood("main", a, SimilarityQueryOptions{}); ok {
		t.Fatal("readNeighborhood served records for a discarded database")
	}
}
