package palace

// Re-review findings 1 and 2 on e90b956 (embed round 5): a repair run whose
// first probe is deleted still learns the model's size from another row, and a
// probe is never queued where a pending row could teach that size first.

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func startRepair(t *testing.T, f *dimsFixture, command string) (seam.PalaceIndexRun, seam.PalaceIndexRun) {
	t.Helper()
	owner := NewIndexService(context.Background(), f.store)
	t.Cleanup(func() { _ = owner.Close() })
	started, err := owner.StartIndex(writerCtx(primeAgent), seam.PalaceIndexStart{CommandID: command, Database: "main", Mode: "repair"})
	if err != nil {
		t.Fatal(err)
	}
	return started, waitIndexRunSettled(t, owner, started.RunID)
}

// Finding 1: index_worker.go settled the deleted probe and finished with the
// mixed sizes untouched.
func TestRepairProbesAgainAfterItsProbeIsDeleted(t *testing.T) {
	f := newDimsFixture(t, 3)
	ids := f.seed(t, 3, 3, 4) // the probe is ids[0]; ids[2] is the stale size
	f.hold.Store(func(n int32) {
		if n == 1 { // delete the probe while its embedding is in flight
			f.edit(t, func(engine *snapshotData) { delete(engine.Memories, ids[0]) })
		}
	})
	started, settled := startRepair(t, f, "probe-deleted")
	if started.Total != 1 {
		t.Fatalf("start = %+v; want the one mixed-size probe", started)
	}
	if settled.Deleted != 1 || settled.Succeeded != 2 || f.vectorLen(t, ids[2]) != 3 || f.posts.Load() != 3 {
		t.Fatalf("settled = %+v, stale row %d, posts %d; want the deleted probe, then a second probe and the 4-dimension row repaired",
			settled, f.vectorLen(t, ids[2]), f.posts.Load())
	}
	t.Logf("probe deleted: total=%d succeeded=%d deleted=%d posts=%d", settled.Total, settled.Succeeded, settled.Deleted, f.posts.Load())
}

// Finding 2: index_repair_dims.go queued a probe on the first failure, and a
// pending row that taught the size first left that probe to re-embed a
// right-size vector for nothing.
func TestRepairQueuesNoProbeARowCouldMakeUnneeded(t *testing.T) {
	f := newDimsFixture(t, 3)
	f.refuse.Store(1)
	ids := f.seed(t, 0, 0, 3, 4) // missing (refused), missing, right size, stale size
	started, settled := startRepair(t, f, "probe-unneeded")
	if started.Total != 2 {
		t.Fatalf("start = %+v; want the two missing rows", started)
	}
	if _, probed := f.run(t, started.RunID).Targets[ids[2]]; probed || f.posts.Load() != 3 {
		t.Fatalf("right-size row targeted=%v, posts %d; want no probe and three embeds", probed, f.posts.Load())
	}
	if settled.Failed != 1 || settled.Succeeded != 2 || f.vectorLen(t, ids[3]) != 3 {
		t.Fatalf("settled = %+v, stale row %d; want the refused row failed and the rest done", settled, f.vectorLen(t, ids[3]))
	}
	t.Logf("no unneeded probe: total=%d succeeded=%d failed=%d posts=%d", settled.Total, settled.Succeeded, settled.Failed, f.posts.Load())
}

// A probe that became unneeded before it ran is dropped, not embedded: here a
// resumed run whose size is known holds a pending probe and a failed one, both
// with right-size vectors. Resume puts the failed one back to pending
// (index_control.go), so both leave the run and nothing is embedded.
func TestResumedRepairDropsAProbeThatIsNoLongerNeeded(t *testing.T) {
	f := newDimsFixture(t, 3)
	ids := f.seed(t, 3, 3)
	f.edit(t, func(engine *snapshotData) {
		at := func(id int64) string { return engine.Memories[id].UpdatedAt.UTC().Format(timeRFC3339Nano) }
		engine.IndexRuns["known"] = indexRun{RunID: "known", CommandID: "start-known", Database: "main", Archive: "active", Mode: "repair",
			State: indexStateRunning, Sequence: 1, Attempt: 1, Revision: 1, Config: f.cfg, CreatedAt: indexNow(), UpdatedAt: indexNow(),
			Profile: seam.PalaceEmbeddingProfile{ConfigRevision: 1, Model: dimsModel, InputScheme: embeddingInputScheme, Dimensions: 3},
			Targets: map[int64]indexTarget{ids[0]: {MemoryID: ids[0], UpdatedAt: at(ids[0])},
				ids[1]: {MemoryID: ids[1], UpdatedAt: at(ids[1]), State: "failed", Code: "x", Message: "refused"}},
			Issues: map[int64]indexIssue{ids[1]: {MemoryID: ids[1], State: "failed", Code: "x", Message: "refused"}}, Total: 2, Pending: 1, Failed: 1}
	})
	owner := NewIndexServiceDeferred(context.Background(), f.store)
	defer owner.Close()
	owner.RecoverAtBoot()
	settled := waitIndexRunSettled(t, owner, "known")
	if f.posts.Load() != 0 || settled.Total != 0 || settled.State != seam.PalaceIndexState(indexStateCompleted) {
		t.Fatalf("resumed = %+v, posts %d; want both probes dropped and nothing embedded", settled, f.posts.Load())
	}
}
