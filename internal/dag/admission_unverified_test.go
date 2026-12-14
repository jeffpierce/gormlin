package dag

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// One child admission that cannot be verified holds only its own task: the
// run is still reconciled, its other tasks stay eligible to advance, and the
// task is reported once, not on every pass.
func TestOneUnverifiedAdmissionDoesNotHoldTheRun(t *testing.T) {
	f := newGoalHoldFixture(t, "a", "b")
	// The reported reason is remembered per attempt process-wide
	// (unverifiedAdmissions), so each run of this test holds its own attempt
	// (go test -count=N reruns it in one process).
	attemptID := seam.NewOpaqueID()
	if err := f.s.mutate(f.run.RunID, func(r *runDoc) error {
		task := r.task("a")
		command := seam.ChildCreateCommand{CommandID: "admission-command"}
		task.Attempts = append(task.Attempts, &attemptDoc{ID: attemptID, Ordinal: 1, State: "pending", Reason: "admission_incomplete", AdmissionPending: &command})
		task.Current, task.State, task.Reason = attemptID, "pending", "admission_incomplete"
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for pass := 1; pass <= 2; pass++ {
		if err := f.s.Reconcile(f.ctx, f.run.RunID); err != nil {
			t.Fatalf("pass %d: one unverified admission held the whole run: %v\n%s", pass, err, f.logs.String())
		}
	}
	if n := strings.Count(f.logs.String(), "DAG task held: child admission unverified"); n != 1 {
		t.Fatalf("the held task was reported %d times in two passes, want once:\n%s", n, f.logs.String())
	}
	var pending bool
	var ready []seam.OpaqueID
	if err := f.s.read(f.run.RunID, func(r *runDoc) error {
		pending = r.task("a").Attempts[len(r.task("a").Attempts)-1].AdmissionPending != nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !pending {
		t.Fatal("the unverified attempt was settled; it must stay pending so no second child is started for it")
	}
	ready, err := f.s.readyTaskIDs(f.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ready {
		if id == "a" {
			t.Fatalf("the held task is eligible for a replacement child: %v", ready)
		}
	}
	if len(ready) != 1 || ready[0] != "b" {
		t.Fatalf("the run's other task did not stay eligible to advance: %v", ready)
	}
}

// A new run can be created after an earlier run's write failed: nothing from
// the failed write refuses, blocks or poisons the next create.
func TestInsertAfterFailedRunWriteSucceeds(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the injection uses Windows sharing semantics: a replacement is denied while the file is open")
	}
	s, logs := dedupeStore(t)
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now()}
	if err := s.insert(run); err != nil {
		t.Fatal(err)
	}
	name, err := s.homes.Files.Path("jobs/dag/run.json")
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err = s.mutate("run", func(r *runDoc) error { r.State = "held"; return nil }); err == nil {
		t.Fatal("the injected write failure did not fail the write")
	}
	var disposition *runWriteDispositionError
	if !errors.As(err, &disposition) || disposition.AttemptedHere {
		t.Fatalf("the failed write must settle as not landed: %#v", err)
	}
	if err = s.insert(&runDoc{RunID: "later", State: "pending", CreatedAt: now()}); err != nil {
		t.Fatalf("a create after a failed run write was refused: %v\n%s", err, logs.String())
	}
	if err = s.read("later", func(*runDoc) error { return nil }); err != nil {
		t.Fatalf("the new run is not readable: %v", err)
	}
	if strings.Contains(logs.String(), "prior_run_unconfirmed") {
		t.Fatalf("the removed refusal came back:\n%s", logs.String())
	}
}
