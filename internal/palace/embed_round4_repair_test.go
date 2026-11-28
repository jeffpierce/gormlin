package palace

// Re-review finding 1 on 14dc759 (embed round 4): a repair run that has not
// learned the model's dimensions does not strand its other rows when the row
// it would learn from fails. The failed row keeps its failure, the next
// candidate becomes the probe, and a scope of one size still costs nothing.

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRepairLearnsDimensionsFromALaterRowWhenTheFirstFails(t *testing.T) {
	repair := func(t *testing.T, f *dimsFixture, command string) (seam.PalaceIndexRun, seam.PalaceIndexRun) {
		t.Helper()
		owner := NewIndexService(context.Background(), f.store)
		t.Cleanup(func() { _ = owner.Close() })
		started, err := owner.StartIndex(writerCtx(primeAgent), seam.PalaceIndexStart{CommandID: command, Database: "main", Mode: "repair"})
		if err != nil {
			t.Fatal(err)
		}
		return started, waitIndexRunSettled(t, owner, started.RunID)
	}
	failedCause := func(f *dimsFixture, runID string, id int64) string {
		return f.run(t, runID).Issues[id].Code
	}

	t.Run("the lowest-ID probe is refused", func(t *testing.T) {
		f := newDimsFixture(t, 3)
		f.refuse.Store(1)
		ids := f.seed(t, 3, 4, 4) // the probe (3) is refused; 4 and 4 are the stale group
		started, settled := repair(t, f, "probe-refused")
		if started.Total != 1 {
			t.Fatalf("start = %+v; want the one mixed-size probe", started)
		}
		if settled.State != seam.PalaceIndexState(indexStateCompletedErrors) || settled.Failed != 1 || settled.Succeeded != 2 || f.posts.Load() != 3 {
			t.Fatalf("settled = %+v, posts %d; want the probe failed and both 4-dimension rows repaired", settled, f.posts.Load())
		}
		if f.vectorLen(t, ids[1]) != 3 || f.vectorLen(t, ids[2]) != 3 || f.vectorLen(t, ids[0]) != 3 {
			t.Fatalf("vectors %d,%d,%d; want the refused row untouched at 3 and the others repaired to 3", f.vectorLen(t, ids[0]), f.vectorLen(t, ids[1]), f.vectorLen(t, ids[2]))
		}
		t.Logf("probe refused: total=%d succeeded=%d failed=%d posts=%d issue=%q", settled.Total, settled.Succeeded, settled.Failed, f.posts.Load(), failedCause(f, started.RunID, ids[0]))
	})

	t.Run("every initial target fails", func(t *testing.T) {
		f := newDimsFixture(t, 3)
		f.refuse.Store(1)
		ids := f.seed(t, 0, 3, 4) // the only initial target (missing) is refused
		started, settled := repair(t, f, "initial-refused")
		if started.Total != 1 {
			t.Fatalf("start = %+v; want only the missing row before dimensions are known", started)
		}
		if settled.Failed != 1 || settled.Succeeded != 2 || f.vectorLen(t, ids[2]) != 3 || f.vectorLen(t, ids[0]) != 0 {
			t.Fatalf("settled = %+v, vectors %d,%d; want the missing row failed and the 4-dimension row repaired", settled, f.vectorLen(t, ids[0]), f.vectorLen(t, ids[2]))
		}
		t.Logf("initial refused: total=%d succeeded=%d failed=%d posts=%d", settled.Total, settled.Succeeded, settled.Failed, f.posts.Load())
	})

	t.Run("one size still costs no probe", func(t *testing.T) {
		f := newDimsFixture(t, 3)
		f.refuse.Store(1)
		f.seed(t, 0, 4, 4)
		_, settled := repair(t, f, "uniform")
		if settled.Total != 1 || settled.Failed != 1 || f.posts.Load() != 1 {
			t.Fatalf("settled = %+v, posts %d; want the failed missing row alone", settled, f.posts.Load())
		}
	})
}
