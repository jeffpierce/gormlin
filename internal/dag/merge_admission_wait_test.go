package dag

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// After an A8 refusal (the resolved hold's inputs came back current during admission) the task is not
// running and will not until the backoff retry admits it. Its own status must say so, with the hold id and
// cause; before the fix it read "ready" and only the log and the run-level hold showed it was blocked.
func TestA8RefusalShowsTaskWaitingWithHoldAndCause(t *testing.T) {
	f := newMergeResolutionFixture(t, false)
	var logs bytes.Buffer
	f.store.log = slog.New(slog.NewTextHandler(&logs, nil))
	if _, err := f.store.ResolveMergeConflict(f.ctx, f.resolution(f.key, "resolved"), f.qualify); err != nil {
		t.Fatal(err)
	}
	run, err := f.store.copyRun(f.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	moved := held("start_predecessor_ref_moved", "a predecessor ref moved during admission")
	if err = f.store.supersedeForAdmission(f.ctx, run, run.task(f.dep.ID), moved); mergeResolutionCause(err) != causeMergeInputsRecurred {
		t.Fatalf("admission cause = %q (%v), want %s", mergeResolutionCause(err), err, causeMergeInputsRecurred)
	}
	after, err := f.store.copyRun(f.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range after.Tasks { // the fixture's synthetic predecessor attempts carry no config revision
		for _, a := range other.Attempts {
			a.ConfigRevision = 1
		}
	}
	snap, err := f.store.snapshotRun(f.ctx, after)
	if err != nil {
		t.Fatal(err)
	}
	var task *seam.DAGTaskSnapshot
	for i := range snap.Tasks {
		if snap.Tasks[i].TaskID == f.dep.ID {
			task = &snap.Tasks[i]
		}
	}
	if task == nil {
		t.Fatalf("task %s missing from status", f.dep.ID)
	}
	if task.State != seam.DAGStatePending || !strings.Contains(task.Reason, causeMergeInputsRecurred) || !strings.Contains(task.Reason, f.key.HoldID) {
		t.Fatalf("status after A8 refusal: state=%s reason=%q, want pending naming %s and hold %s", task.State, task.Reason, causeMergeInputsRecurred, f.key.HoldID)
	}
	// The stored state stays the one a resolved hold requires, so the backoff retry still admits the task.
	if ids, err := f.store.readyTaskIDs(f.run.RunID); err != nil || len(ids) != 1 || ids[0] != f.dep.ID {
		t.Fatalf("the waiting task is no longer eligible for the backoff retry: %v, %v", ids, err)
	}
	if _, err := currentMergeConflict(after, f.key); err != nil {
		t.Fatalf("the resolved hold no longer reads current: %v", err)
	}
	if !strings.Contains(logs.String(), "task_shown_as=pending") || !strings.Contains(logs.String(), "wait_recorded=true") {
		t.Fatalf("the ERROR receipt does not say what status shows:\n%s", logs.String())
	}
}
