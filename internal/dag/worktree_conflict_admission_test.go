package dag

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// A ref that moves while admission runs and is back by the time the fresh inputs are folded leaves the hold's
// inputs current. Nothing is written then, so admission must not report errMergeSuperseded (a replacement was
// written, expect another pass): the task would stay ready with nothing to wake it.
func TestAdmissionRefusesWithCauseWhenRefMovedBackAndNothingWasWritten(t *testing.T) {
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
	task := run.task(f.dep.ID)
	moved := held("start_predecessor_ref_moved", "a predecessor ref moved during admission")
	if !replaceableMergeInputs(moved) {
		t.Fatalf("probe cause is not replaceable: %v", moved)
	}
	err = f.store.supersedeForAdmission(f.ctx, run, task, moved)
	if errors.Is(err, errMergeSuperseded) {
		t.Fatalf("admission reported a replacement for a hold it left unchanged: %v", err)
	}
	if mergeResolutionCause(err) != "merge_conflict_inputs_recurred" {
		t.Fatalf("admission cause = %q (%v), want merge_conflict_inputs_recurred", mergeResolutionCause(err), err)
	}
	after, err := f.store.copyRun(f.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if c := after.task(f.dep.ID).MergeConflict; c == nil || c.ID != f.key.HoldID {
		t.Fatalf("the hold was changed although inputs were current: %+v", c)
	}
	if !strings.Contains(logs.String(), "level=ERROR") || !strings.Contains(logs.String(), "cause=merge_conflict_inputs_recurred") {
		t.Fatalf("no ERROR receipt with the cause:\n%s", logs.String())
	}
}
