package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDAGSummaryRestartsAndRepairsWithoutSharedIndex(t *testing.T) {
	s, files, _ := activeSetStore(t, nil)
	writeSummaryJob(t, s, "run-1", 1, StateDone)
	waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady)
	closeSummaryStore(t, s)

	s, _, logs := activeSetStore(t, files)
	noBody := func(Job) (seam.DAGRunSummary, error) {
		return seam.DAGRunSummary{}, errors.New("unexpected body projection on a clean restart")
	}
	if page := waitDAGSummary(t, s, noBody, DAGSummaryReady); len(page.Runs) != 1 {
		t.Fatalf("clean reopen: %+v", page)
	}
	s.mu.Lock()
	indexWasCold := s.active == nil && s.build == nil && s.scanned == nil
	s.mu.Unlock()
	if !indexWasCold {
		t.Fatal("opening a current summary accessed the file inventory or shared index")
	}
	closeSummaryStore(t, s)
	if line := logs.logLine(t, "dag summary refresh"); line == nil || line["source"] != "disk" {
		t.Fatalf("clean reopen did not use saved projection: %v", line)
	}

	// Simulate a crash after the file write and before opening the catalog to
	// flush its projection. The earlier compact file still exists.
	s, _, _ = activeSetStore(t, files)
	writeSummaryJob(t, s, "run-2", 2, StateDone)
	if _, err := os.Stat(mustPath(t, files, dagSummaryMarker)); err != nil {
		t.Fatal(err)
	}
	closeSummaryStore(t, s)
	s, _, _ = activeSetStore(t, files)
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady); len(page.Runs) != 2 || page.Runs[0].RunID != "run-2" {
		t.Fatalf("pending marker recovery: %+v", page)
	}
	if _, err := os.Stat(mustPath(t, files, dagSummaryMarker)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pending marker remained after the backfill: %v", err)
	}

	if err := s.Archive("run-2"); err != nil {
		t.Fatal(err)
	}
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady); len(page.Runs) != 1 || page.Runs[0].RunID != "run-1" {
		t.Fatalf("archive: %+v", page)
	}
	if err := s.Unarchive("run-2"); err != nil {
		t.Fatal(err)
	}
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady); len(page.Runs) != 2 || page.Runs[0].RunID != "run-2" {
		t.Fatalf("restore: %+v", page)
	}
	if err := s.Delete("run-2", "test"); err != nil {
		t.Fatal(err)
	}
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady); len(page.Runs) != 1 || page.Runs[0].RunID != "run-1" {
		t.Fatalf("delete: %+v", page)
	}
	closeSummaryStore(t, s)
}

func TestDAGSummaryUsesObservedFileAfterUncertainWriteAndRefusesSequenceCollision(t *testing.T) {
	s, files, _ := activeSetStore(t, nil)
	writeSummaryJob(t, s, "old", 1, StateDone)
	waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady)
	s.writeJSON = func(path string, v any) error {
		if err := files.WriteJSON(path, v); err != nil {
			return err
		}
		return errors.New("confirmation lost after replacement")
	}
	job := Job{ID: "old", Kind: TrackedDAGKind, State: StateFailed, Body: json.RawMessage("1")}
	if err := s.Write(job); err == nil {
		t.Fatal("replacement failure was swallowed")
	}
	s.writeJSON = nil
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady); len(page.Runs) != 1 || page.Runs[0].State != StateFailed {
		t.Fatalf("uncertain replacement repair: %+v", page)
	}
	writeSummaryJob(t, s, "new", 1, StateDone)
	page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryIncomplete)
	if page.Cause != "duplicate run sequence 1" {
		t.Fatalf("sequence collision: %+v", page)
	}
	if err := s.Delete("new", "test"); err != nil {
		t.Fatal(err)
	}
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady); len(page.Runs) != 1 || page.Runs[0].RunID != "old" {
		t.Fatalf("after sequence collision was removed: %+v", page)
	}
	closeSummaryStore(t, s)
}

func projectSummaryJob(job Job) (seam.DAGRunSummary, error) {
	row := seam.DAGRunSummary{RunID: seam.OpaqueID(job.ID), State: seam.DAGTaskState(job.State), Progress: &seam.DAGTaskCounts{}}
	return row, json.Unmarshal(job.Body, &row.Sequence)
}

func writeSummaryJob(t *testing.T, s *Store, id string, sequence int64, state string) {
	t.Helper()
	if err := s.Write(Job{ID: id, Kind: TrackedDAGKind, State: state, Body: json.RawMessage(fmt.Sprint(sequence))}); err != nil {
		t.Fatal(err)
	}
}

func waitDAGSummary(t *testing.T, s *Store, project dagSummaryProjector, want DAGSummaryState) DAGSummaryPage {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		page, err := s.ReadDAGSummaryPage(context.Background(), 0, project)
		if err != nil {
			t.Fatal(err)
		}
		if page.State != DAGSummaryReady && (page.HasMore || page.NextBeforeSequence != 0 || len(page.Runs) != 0) {
			t.Fatalf("a partial catalog issued a cursor: %+v", page)
		}
		if page.State == want {
			return page
		}
		if time.Now().After(deadline) {
			t.Fatalf("wanted %s: %+v", want, page)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func closeSummaryStore(t *testing.T, s *Store) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := s.Close()
		if err == nil {
			return
		}
		if !errors.Is(err, ErrStoreBusy) || time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
