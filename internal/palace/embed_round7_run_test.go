package palace

// Senior re-review findings 1 to 3 on 9f8abb4 (embed round 7): a repair skip
// reads the row under the lock that removes its target, a target is queued
// once when the run learns its size, and the first-vector commit checks that
// its run is still running.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func saveRun(t *testing.T, f *dimsFixture, runID, mode, state string, dims int, ids ...int64) {
	t.Helper()
	f.edit(t, func(engine *snapshotData) {
		targets := map[int64]indexTarget{}
		for _, id := range ids {
			targets[id] = indexTarget{MemoryID: id, UpdatedAt: engine.Memories[id].UpdatedAt.UTC().Format(timeRFC3339Nano)}
		}
		engine.IndexRuns[runID] = indexRun{RunID: runID, CommandID: "start-" + runID, Database: "main", Archive: "active", Mode: mode,
			State: state, Sequence: 1, Attempt: 1, Revision: 1, Config: f.cfg, CreatedAt: indexNow(), UpdatedAt: indexNow(),
			Profile: seam.PalaceEmbeddingProfile{ConfigRevision: 1, Model: dimsModel, InputScheme: embeddingInputScheme, Dimensions: dims},
			Targets: targets, Issues: map[int64]indexIssue{}, Total: len(ids), Pending: len(ids)}
	})
}

// Finding 1: index_repair_dims.go read the row, then removed its target in a
// separate save; a text edit between them cleared the vector and the row left
// the repair. The row the skip judges is now the one under the removing lock.
func TestRepairSkipJudgesTheRowUnderTheRemovingLock(t *testing.T) {
	f := newDimsFixture(t, 3)
	ids := f.seed(t, 3)
	saveRun(t, f, "edited", "repair", indexStateRunning, 3, ids[0])
	run := f.run(t, "edited") // the worker's copy, read before the edit
	f.edit(t, func(engine *snapshotData) {
		memory := engine.Memories[ids[0]]
		memory.Content, memory.Vector, memory.UpdatedAt = "edited text", nil, memory.UpdatedAt.Add(time.Second)
	})
	owner := NewIndexServiceDeferred(context.Background(), f.store)
	defer owner.Close()
	skip, err := owner.skipUnneededRepairTarget(run, run.Targets[ids[0]])
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := f.run(t, "edited").Targets[ids[0]]; skip || !kept {
		t.Fatalf("skip=%v kept=%v; want an edited row with no vector kept as a repair target", skip, kept)
	}
}

// Finding 2: when the first vector taught the size, the worker appended every
// pending other-size target, including one still waiting in its queue. The
// second visit retried a failed embed and erased the failure.
func TestLearnedSizeQueuesEachTargetOnce(t *testing.T) {
	f := newDimsFixture(t, 3)
	ids := f.seed(t, 0, 4) // a missing row, then a stale-size row already targeted
	saveRun(t, f, "twice", "repair", indexStateRunning, 0, ids...)
	f.later.Store(4) // the stale row's first embed returns the wrong size and fails
	f.hold.Store(func(n int32) {
		if n == 3 { // a second visit would now succeed
			f.later.Store(0)
		}
	})
	owner := NewIndexServiceDeferred(context.Background(), f.store)
	defer owner.Close()
	owner.RecoverAtBoot()
	settled := waitIndexRunSettled(t, owner, "twice")
	target := f.run(t, "twice").Targets[ids[1]]
	if f.posts.Load() != 2 || target.State != "failed" || settled.Failed != 1 || settled.Succeeded != 1 {
		t.Fatalf("settled = %+v, stale target %+v, posts %d; want one visit and its failure kept", settled, target, f.posts.Load())
	}
	t.Logf("learned size: posts=%d stale target=%s", f.posts.Load(), target.State)
}

// Finding 3: semantic_embed.go checked the context before taking the lock; a
// Stop that persisted stopping in between let the first vector commit and its
// target read succeeded. The commit now refuses a run that is not running.
func TestCommitRefusesARunThatIsStopping(t *testing.T) {
	for _, dims := range []int{0, 3} {
		f := newDimsFixture(t, 3)
		ids := f.seed(t, 0)
		saveRun(t, f, "stopping", "missing", indexStateStopping, dims, ids[0])
		run := f.run(t, "stopping")
		updated := run.Targets[ids[0]].UpdatedAt
		ctx := withCapturedEmbedding(withIndexRunTrace(workerContext(context.Background(), WriterKindIndexWorker, "stopping"), "stopping"), f.cfg, &run.Profile)
		_, err := f.store.embedMemory(ctx, seam.PalaceEmbedRequest{CommandID: targetCommandID("stopping", ids[0], updated), Database: "main", MemoryID: ids[0]}, updated)
		saved := f.run(t, "stopping")
		if !errors.Is(err, context.Canceled) || f.vectorLen(t, ids[0]) != 0 || saved.Targets[ids[0]].State != "" || saved.Profile.Dimensions != dims {
			t.Fatalf("dims %d: err %v, vector %d, target %+v, run dims %d; want the commit refused and nothing saved",
				dims, err, f.vectorLen(t, ids[0]), saved.Targets[ids[0]], saved.Profile.Dimensions)
		}
	}
}
