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
	logs.Reset()
	for i := 0; i < 2; i++ {
		err = f.store.supersedeForAdmission(f.ctx, run, task, moved)
		if mergeResolutionCause(err) != causeMergeInputsRecurred {
			t.Fatalf("refusal %d cause = %q (%v)", i+1, mergeResolutionCause(err), err)
		}
	}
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
	warnings := 0
	for _, line := range strings.Split(logs.String(), "\n") {
		if !strings.Contains(line, "DAG admission found the merge inputs current again") {
			continue
		}
		if !strings.Contains(line, "level=WARN") || !strings.Contains(line, "cause=merge_conflict_inputs_recurred") {
			t.Errorf("each admission refusal must WARN with its cause: %s", line)
		}
		warnings++
	}
	if warnings != 2 {
		t.Fatalf("expected one receipt per refusal (2), got %d:\n%s", warnings, logs.String())
	}
}
