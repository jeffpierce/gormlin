package jobfiles

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

// oldMarkInterrupted is MarkInterrupted as it was before the active set: it
// walks every job of the full index.
func oldMarkInterrupted(s *Store) (int, error) {
	jobs, err := s.ListEnvelopes("")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, job := range jobs {
		if job.Kind == "command" || job.Kind == "goal" || job.Kind == "dag" || (job.State != StateRunning && job.State != StateHeld) {
			continue
		}
		job, err := s.Read(job.ID)
		if err != nil {
			return n, err
		}
		job.Cause = strings.TrimSpace("Gormlin stopped while this job was " + job.State + ". " + job.Cause)
		job.State = StateInterrupted
		if err := s.Write(job); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func TestMarkInterruptedOnTheSetMarksWhatTheFullIndexMarks(t *testing.T) {
	kinds := []string{"command", "dag", "goal", "child", "setup", "other"}
	states := []string{StateRunning, StateHeld, StateDone, StateFailed, StateCancelled, StateInterrupted}
	populate := func(s *Store) {
		for i := 0; i < 60; i++ {
			id := fmt.Sprintf("m-%02d", i)
			if err := s.Write(Job{ID: id, Kind: kinds[i%len(kinds)], State: states[(i/2)%len(states)], Cause: "c" + id}); err != nil {
				t.Fatal(err)
			}
		}
	}
	snapshot := func(s *Store) map[string]string {
		out := map[string]string{}
		list, err := s.List("")
		if err != nil {
			t.Fatal(err)
		}
		for _, job := range list {
			out[job.ID] = job.State + "|" + job.Cause
		}
		return out
	}

	// Store A runs the new pass through a restart; store B runs the old one.
	a0, filesA, _ := activeSetStore(t, nil)
	a0.ListActiveEnvelopes("")
	populate(a0)
	if err := a0.Close(); err != nil {
		t.Fatal(err)
	}
	a1, _, logsA := activeSetStore(t, filesA)
	gotA, err := a1.MarkInterrupted()
	if err != nil {
		t.Fatal(err)
	}
	if line := logsA.logLine(t, "jobs active set loaded"); line == nil || line["source"] != "file" {
		t.Fatalf("MarkInterrupted did not use the saved set: %v", line)
	}
	if logsA.count("jobs index built") != 0 {
		t.Fatal("MarkInterrupted read the whole jobs folder")
	}

	b0, filesB, _ := activeSetStore(t, nil)
	populate(b0)
	if err := b0.Close(); err != nil {
		t.Fatal(err)
	}
	b1, _, _ := activeSetStore(t, filesB)
	gotB, err := oldMarkInterrupted(b1)
	if err != nil {
		t.Fatal(err)
	}
	if gotA == 0 || gotA != gotB {
		t.Fatalf("marked %d with the set, %d with the full index", gotA, gotB)
	}
	stateA, stateB := snapshot(a1), snapshot(b1)
	if len(stateA) != len(stateB) {
		t.Fatalf("%d vs %d jobs", len(stateA), len(stateB))
	}
	for id, want := range stateB {
		if stateA[id] != want {
			t.Fatalf("%s: set pass left %q, full-index pass left %q", id, stateA[id], want)
		}
	}
	// And the set now matches the disk after the pass's own writes.
	assertAllViews(t, "after MarkInterrupted", a1)
}

func TestReplaceReconcileUpdatesOnlyItsEntryAndDoesNotRebuild(t *testing.T) {
	s, _, _ := replacementFixture(t)
	logs := &syncBuffer{}
	s.log = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	other := Job{ID: "other", Kind: "child", State: StateRunning, Title: "other"}
	if err := s.Write(other); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(""); err != nil { // the index exists
		t.Fatal(err)
	}
	if _, err := s.ListActiveEnvelopes(""); err != nil {
		t.Fatal(err)
	}
	built := logs.count("jobs index built")
	for round := 0; round < 5; round++ {
		original, err := s.Read("child")
		if err != nil {
			t.Fatal(err)
		}
		next := original
		next.State, next.Body = StateRunning, []byte(fmt.Sprintf(`{"round":%d}`, round))
		next = PrepareActiveReplacement(next)
		matched, attempted, notify, err := s.ReplaceActiveIfUnchangedDeferred(context.Background(), original, next)
		if err != nil || !matched {
			t.Fatalf("round %d: %v %v", round, matched, err)
		}
		notify()
		if confirmed, err := s.ConfirmActiveReplacement(context.Background(), attempted); err != nil || !confirmed {
			t.Fatalf("round %d confirm: %v %v", round, confirmed, err)
		}
	}
	if now := logs.count("jobs index built"); now != built {
		t.Fatalf("replace-reconcile rebuilt the index %d times", now-built)
	}
	if logs.count("jobs index entry reconciled") != 5 {
		t.Fatalf("reconcile not logged per replacement: %s", logs.String())
	}
	listed, err := s.List("")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, job := range listed {
		if job.ID == "child" {
			found = string(job.Body) == `{"round":4}` && job.State == StateRunning
		}
	}
	if !found {
		t.Fatal("the reconciled entry is not the replaced one in the index")
	}
	assertAllViews(t, "after reconcile", s)
	if logs.count("jobs index built") != built {
		t.Fatal("a listing rebuilt the index after reconcile")
	}
}

func TestBackgroundBuildNamesItsTriggerAndChecksTheSet(t *testing.T) {
	s, _, logs := activeSetStore(t, nil)
	s.Write(Job{ID: "a", Kind: "child", State: StateRunning})
	s.Write(Job{ID: "b", Kind: "child", State: StateHeld})
	s.ListActiveEnvelopes("")
	// Forget the index and damage the set behind the store's back: the full build must notice.
	s.mu.Lock()
	s.active, s.indexedKinds, s.allIndexed = nil, nil, false
	delete(s.aset.jobs, "a")
	s.mu.Unlock()
	if err := <-s.BuildIndexInBackground("boot_background"); err != nil {
		t.Fatal(err)
	}
	if n := logs.count("jobs index built"); n != 2 || !strings.Contains(logs.String(), `"trigger":"boot_background"`) {
		t.Fatalf("index built %d times, trigger boot_background missing: %s", n, logs.String())
	}
	warn := logs.logLine(t, "jobs active set differed from the full index")
	if warn == nil || warn["missing"].(float64) != 1 {
		t.Fatalf("drift not reported: %v", warn)
	}
	if err := <-s.BuildIndexInBackground("boot_background"); err != nil || logs.count("jobs index built") != 2 {
		t.Fatalf("a second request rebuilt: %v", err)
	}
	assertAllViews(t, "after the drift repair", s)
}
