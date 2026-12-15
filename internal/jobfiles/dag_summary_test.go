package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDAGSummaryPublicationRefreshesTheDAGView(t *testing.T) {
	s, _, _ := activeSetStore(t, nil)
	writeSummaryJob(t, s, "run", 1, StateDone)
	topics := &topicLog{}
	s.SetStateChangeSink(topics)
	ready := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady)
	if len(ready.Runs) != 1 {
		t.Fatalf("expected one run, got %+v", ready)
	}
	closeSummaryStore(t, s)
	got := topics.take()
	if len(got) != 1 || got[0] != seam.StateTopicDAG {
		t.Fatalf("summary publication notified %v, want only the DAG view", got)
	}
}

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
	indexWasCold := s.active == nil && len(s.builds) == 0 && s.scanned == nil
	s.mu.Unlock()
	if !indexWasCold {
		t.Fatal("opening a current summary accessed the retained scan cache or shared index")
	}
	closeSummaryStore(t, s)
	if line := logs.logLine(t, "dag summary refresh"); line == nil || line["source"] != "disk" {
		t.Fatalf("clean reopen did not use saved projection: %v", line)
	}

	// Simulate a crash after the file write and before opening the catalog to
	// flush its projection. The earlier compact file still exists.
	s, _, _ = activeSetStore(t, files)
	writeSummaryJob(t, s, "run-2", 2, StateDone)
	if err := s.writePendingMarker(dagSummaryMarker); err != nil {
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

func TestDAGSummaryUsesObservedFileAfterUncertainWrite(t *testing.T) {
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
	closeSummaryStore(t, s)
}

func TestDAGSummaryRejectsUnmarkedReplacementAndPlacement(t *testing.T) {
	s, files, _ := activeSetStore(t, nil)
	writeSummaryJob(t, s, "run", 1, StateDone)
	waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady)
	closeSummaryStore(t, s)

	// Use the physical operations the older executable uses, without a
	// Store to maintain projection state or a pending marker.
	rel := KindFolder(TrackedDAGKind) + "/run.json"
	path := mustPath(t, files, rel)
	old, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var job Job
	if err := files.ReadJSON(rel, &job); err != nil {
		t.Fatal(err)
	}
	job.Body = json.RawMessage("2")
	if err := files.WriteJSON(rel, job); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	now, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if now.Size() != old.Size() || !now.ModTime().Equal(old.ModTime()) {
		t.Fatalf("replacement fixture did not preserve mtime and size: %v vs %v", old, now)
	}
	if _, err := os.Stat(mustPath(t, files, dagSummaryMarker)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected marker after unmediated replacement: %v", err)
	}
	s, _, logs := activeSetStore(t, files)
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady); len(page.Runs) != 1 || page.Runs[0].Sequence != 2 {
		t.Fatalf("replacement recovery: %+v", page)
	}
	closeSummaryStore(t, s)
	if line := logs.logLine(t, "dag summary refresh"); line["source"] != "backfill" || line["cause"] != "projection_inventory_changed" {
		t.Fatalf("missing replacement cause: %v", line)
	}

	archived := KindArchiveFolder(TrackedDAGKind) + "/run.json"
	if err := files.Move(rel, archived); err != nil {
		t.Fatal(err)
	}
	s, _, _ = activeSetStore(t, files)
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady); len(page.Runs) != 0 {
		t.Fatalf("archive recovery: %+v", page)
	}
	closeSummaryStore(t, s)
	if err := files.Move(archived, rel); err != nil {
		t.Fatal(err)
	}
	s, _, _ = activeSetStore(t, files)
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady); len(page.Runs) != 1 || page.Runs[0].Sequence != 2 {
		t.Fatalf("restore recovery: %+v", page)
	}
	closeSummaryStore(t, s)
}

func TestDAGSummaryAmbiguousPlacementWaitsForAffectedRun(t *testing.T) {
	s, files, logs := activeSetStore(t, nil)
	writeSummaryJob(t, s, "conflict", 1, StateDone)
	job := Job{ID: "conflict", Kind: TrackedDAGKind, State: StateDone, Body: json.RawMessage("1")}
	if err := files.WriteJSON(KindArchiveFolder(TrackedDAGKind)+"/conflict.json", job); err != nil {
		t.Fatal(err)
	}
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryIncomplete); !strings.Contains(page.Cause, "ambiguous_placement") {
		t.Fatalf("ambiguous placement: %+v", page)
	}
	time.Sleep(1100 * time.Millisecond) // past the previous unconditional retry delay
	waitDAGSummary(t, s, projectSummaryJob, DAGSummaryIncomplete)
	writeSummaryJob(t, s, "unrelated", 2, StateDone)
	waitDAGSummary(t, s, projectSummaryJob, DAGSummaryIncomplete)

	if err := files.Remove(KindArchiveFolder(TrackedDAGKind) + "/conflict.json"); err != nil {
		t.Fatal(err)
	}
	writeSummaryJob(t, s, "conflict", 1, StateFailed)
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady); len(page.Runs) != 2 {
		t.Fatalf("affected write did not rearm backfill: %+v", page)
	}
	closeSummaryStore(t, s)
	if got := logs.count("dag summary refresh"); got != 2 {
		t.Fatalf("expected one conflict and one recovery across polls and writes, got %d refreshes", got)
	}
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
		page, err := s.ReadDAGSummaryPage(context.Background(), 0, "", project)
		if err != nil {
			t.Fatal(err)
		}
		if page.State != DAGSummaryReady && (page.HasMore || page.NextBeforeSequence != 0 || page.NextBeforeRunID != "" || len(page.Runs) != 0) {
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
	// Close joins the summary refresh and the index build this store started, so
	// it is not busy. Polling here would only hide it if that regressed.
	if err := s.Close(); err != nil {
		t.Fatalf("close after the store's own background work: %v", err)
	}
}
