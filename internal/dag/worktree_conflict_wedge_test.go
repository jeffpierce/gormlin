package dag

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Exercise the actual refusal owner; a busy sibling must neither prevent
// the task's own ERROR nor generate a second owner for it.
func TestA8TaskWedgeWithBusySibling(t *testing.T) {
	f := newMergeResolutionFixture(t, false)
	var logs bytes.Buffer
	f.store.log = slog.New(slog.NewTextHandler(&logs, nil))
	if _, err := f.store.ResolveMergeConflict(f.ctx, f.resolution(f.key, "resolved"), f.qualify); err != nil {
		t.Fatal(err)
	}
	refuse := func() {
		t.Helper()
		r, err := f.store.copyRun(f.run.RunID)
		if err != nil {
			t.Fatal(err)
		}
		task := r.task(f.dep.ID)
		cause := held("start_predecessor_ref_moved", "a predecessor ref moved during admission")
		if err = f.store.supersedeForAdmission(f.ctx, r, task, cause); mergeResolutionCause(err) != causeMergeInputsRecurred {
			t.Fatalf("refusal cause: %v", err)
		}
	}
	refuse()
	if strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("first refusal must not ERROR: %s", logs.String())
	}
	if err := f.store.mutate(f.run.RunID, func(r *runDoc) error {
		// Backdate the persisted wait without making this regression depend
		// on the new field at compile time on the old branch.
		aged, err := json.Marshal(map[string]string{"admission_wait_since": time.Now().UTC().Add(-5 * time.Minute).Format(time.RFC3339Nano)})
		if err != nil {
			return err
		}
		// Independent sibling; neither a predecessor nor the refused task.
		r.Tasks = append(r.Tasks, &taskDoc{ID: "busy-sibling", Key: "busy-sibling", State: "running"})
		return json.Unmarshal(aged, r.task(f.dep.ID).MergeConflict)
	}); err != nil {
		t.Fatal(err)
	}
	refuse()
	if err := f.store.mutate(f.run.RunID, func(r *runDoc) error {
		r.task("busy-sibling").State = "completed"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	refuse()
	got := logs.String()
	if strings.Count(got, "level=ERROR") != 1 || !strings.Contains(got, "DAG task admission wedged") || !strings.Contains(got, "task_id="+string(f.dep.ID)) {
		t.Fatalf("want one ERROR for the A8 task despite the busy sibling: %s", got)
	}
	if count := strings.Count(got, `level=WARN msg="DAG admission found the merge inputs current again"`); count != 3 {
		t.Fatalf("expected one A8 WARN per actual refusal, got %d: %s", count, got)
	}
	// A new resolution clears the wait reason. Even if a hold ID is reused,
	// the next refusal must start its own age rather than inherit the old one.
	if err := f.store.mutate(f.run.RunID, func(r *runDoc) error {
		r.task(f.dep.ID).Reason = ""
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	refuse()
	saved, err := f.store.copyRun(f.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	wait := saved.task(f.dep.ID).MergeConflict
	raw, err := json.Marshal(wait)
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		Since  string `json:"admission_wait_since"`
		Wedged bool   `json:"admission_wait_wedged"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Wedged || time.Since(parseTime(meta.Since)) >= 5*time.Minute {
		t.Fatalf("new wait inherited the old wedge: %+v", meta)
	}
	if strings.Count(logs.String(), "level=ERROR") != 1 {
		t.Fatalf("new wait paged without reaching its own bound: %s", logs.String())
	}
}

func TestA8WedgeDoesNotClaimSavedIfMarkerWriteFails(t *testing.T) {
	f := newMergeResolutionFixture(t, false)
	if _, err := f.store.ResolveMergeConflict(f.ctx, f.resolution(f.key, "resolved"), f.qualify); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.store.recordMergeAdmissionWait(f.ctx, f.run.RunID, f.dep.ID, f.key.HoldID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.mutate(f.run.RunID, func(r *runDoc) error {
		r.task(f.dep.ID).MergeConflict.AdmissionWaitSince = time.Now().UTC().Add(-mergeAdmissionWedgeAfter).Format(time.RFC3339Nano)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	path, err := f.store.homes.Files.Path("jobs/dag/run.json")
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "saved-run.json")
	if err := os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	var disposition *runWriteDispositionError
	if _, wedged, err := f.store.recordMergeAdmissionWait(f.ctx, f.run.RunID, f.dep.ID, f.key.HoldID); wedged || !errors.As(err, &disposition) || disposition.Cause == nil {
		t.Fatalf("failed marker write reported wedged=%t, err=%v", wedged, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backup, path); err != nil {
		t.Fatal(err)
	}
	if _, wedged, err := f.store.recordMergeAdmissionWait(f.ctx, f.run.RunID, f.dep.ID, f.key.HoldID); !wedged || err != nil {
		t.Fatalf("marker write after repair reported wedged=%t, err=%v", wedged, err)
	}
	if _, wedged, err := f.store.recordMergeAdmissionWait(f.ctx, f.run.RunID, f.dep.ID, f.key.HoldID); wedged || err != nil {
		t.Fatalf("duplicate marker on next attempt: wedged=%t, err=%v", wedged, err)
	}
}
