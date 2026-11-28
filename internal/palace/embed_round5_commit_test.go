package palace

// Re-review findings 3 and 4 on e90b956 (embed round 5): a run's first vector
// and the size it teaches the run are one save, so a restart between them
// cannot re-embed that row over the vector; and the pinned cohort uses the
// model's canonical spelling, so an alias-only edit leaves it unchanged.

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// commitFirstEmbedding saves a running run with no dimensions and makes its
// first embedding exactly as the worker does, then stops: what a restart after
// that commit finds on disk.
func commitFirstEmbedding(t *testing.T, f *dimsFixture, runID, mode string, id int64) {
	t.Helper()
	var updated string
	f.edit(t, func(engine *snapshotData) {
		updated = engine.Memories[id].UpdatedAt.UTC().Format(timeRFC3339Nano)
		engine.IndexRuns[runID] = indexRun{RunID: runID, CommandID: "start-" + runID, Database: "main", Archive: "active", Mode: mode,
			State: indexStateRunning, Sequence: 1, Attempt: 1, Revision: 1, Config: f.cfg, CreatedAt: indexNow(), UpdatedAt: indexNow(),
			Profile: seam.PalaceEmbeddingProfile{ConfigRevision: 1, Model: dimsModel, InputScheme: embeddingInputScheme},
			Targets: map[int64]indexTarget{id: {MemoryID: id, UpdatedAt: updated}}, Issues: map[int64]indexIssue{}, Total: 1, Pending: 1}
	})
	profile := f.run(t, runID).Profile
	ctx := withCapturedEmbedding(withIndexRunTrace(workerContext(context.Background(), WriterKindIndexWorker, runID), runID), f.cfg, &profile)
	if _, err := f.store.embedMemory(ctx, seam.PalaceEmbedRequest{CommandID: targetCommandID(runID, id, updated), Database: "main", MemoryID: id}, updated); err != nil {
		t.Fatal(err)
	}
}

// Finding 3: semantic_embed.go saved the vector and index_worker.go saved the
// learned profile separately; a restart between them resumed with no size and
// re-embedded the row, here after a same-name model swap.
func TestFirstVectorAndItsSizeAreOneSave(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		f := newDimsFixture(t, 3)
		ids := f.seed(t, 0)
		commitFirstEmbedding(t, f, "crash", "missing", ids[0])
		saved := f.run(t, "crash")
		if saved.Profile.Dimensions != 3 || saved.Targets[ids[0]].State != "succeeded" {
			t.Fatalf("after the vector's save: dims %d, target %+v; want 3 and succeeded in the same save", saved.Profile.Dimensions, saved.Targets[ids[0]])
		}
		f.dims.Store(4) // the embedder now returns another size
		owner := NewIndexServiceDeferred(context.Background(), f.store)
		defer owner.Close()
		owner.RecoverAtBoot()
		settled := waitIndexRunSettled(t, owner, "crash")
		if settled.Succeeded != 1 || f.posts.Load() != 1 || f.vectorLen(t, ids[0]) != 3 {
			t.Fatalf("resumed = %+v, posts %d, vector %d; want no second embed and the first vector kept", settled, f.posts.Load(), f.vectorLen(t, ids[0]))
		}
		t.Logf("restart after first vector: dims=%d posts=%d vector=%d", saved.Profile.Dimensions, f.posts.Load(), f.vectorLen(t, ids[0]))
	})
	t.Run("repair adds what the size implies in that save", func(t *testing.T) {
		f := newDimsFixture(t, 3)
		ids := f.seed(t, 0, 4)
		commitFirstEmbedding(t, f, "crash-repair", "repair", ids[0])
		if target, added := f.run(t, "crash-repair").Targets[ids[1]]; !added || target.State != "" {
			t.Fatalf("after the vector's save: stale-size row target %+v (added %v); want it pending", target, added)
		}
		owner := NewIndexServiceDeferred(context.Background(), f.store)
		defer owner.Close()
		owner.RecoverAtBoot()
		settled := waitIndexRunSettled(t, owner, "crash-repair")
		if settled.Succeeded != 2 || f.posts.Load() != 2 || f.vectorLen(t, ids[1]) != 3 {
			t.Fatalf("resumed = %+v, posts %d, stale row %d; want it repaired and the first row not re-embedded", settled, f.posts.Load(), f.vectorLen(t, ids[1]))
		}
	})
}

// Finding 4: cohortFromProfile copied the recorded spelling, so a new record
// under "m:latest" after an alias-only edit changed the pinned cohort and
// retired similarity state built under "m".
func TestAliasOnlyEditKeepsThePinnedCohort(t *testing.T) {
	f := newDimsFixture(t, 3)
	record := func(runID, model, at string) {
		f.edit(t, func(engine *snapshotData) {
			engine.IndexRuns[runID] = indexRun{RunID: runID, Database: "main", Mode: "missing", State: indexStateCompleted, CreatedAt: at, UpdatedAt: at,
				Profile: seam.PalaceEmbeddingProfile{ConfigRevision: 1, Model: model, InputScheme: embeddingInputScheme, Dimensions: 3},
				Targets: map[int64]indexTarget{}, Issues: map[int64]indexIssue{}}
		})
	}
	record("before", "nomic", "2026-11-27T10:00:00Z")
	built, _ := PinnedCohortFromStore(f.store, "nomic")
	record("after", "nomic:latest", "2026-11-27T11:00:00Z") // the same model, written after the edit
	now, _ := PinnedCohortFromStore(f.store, "nomic:latest")
	if now != built || built.Model != "nomic" {
		t.Fatalf("pinned cohort before %+v, after an alias-only edit %+v; want one canonical cohort", built, now)
	}
	if fallback, _ := PinnedCohortFromStore(nil, "nomic:latest"); fallback.Model != "nomic" {
		t.Fatalf("fallback cohort %+v; want the canonical name", fallback)
	}
}
