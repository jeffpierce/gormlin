package jobfiles

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDAGSummaryWriteContinuesWhenLegacyMarkerAndSnapshotAreBlocked(t *testing.T) {
	s, files, _ := activeSetStore(t, nil)
	writeSummaryJob(t, s, "run", 1, StateDone)
	waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady)
	closeSummaryStore(t, s)

	marker := mustPath(t, files, dagSummaryMarker)
	if err := os.Mkdir(marker, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(marker, "obstruction"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot := mustPath(t, files, dagSummaryFile)
	handle, err := os.Open(snapshot) // Windows denies rename/remove over this open handle.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if err := files.Remove(dagSummaryFile); err == nil {
		t.Fatal("fixture did not block snapshot removal")
	}

	s, _, logs := activeSetStore(t, files)
	if err := s.writePendingMarker(dagSummaryMarker); err == nil {
		t.Fatal("fixture did not block marker creation")
	}
	job := Job{ID: "run", Kind: TrackedDAGKind, State: StateFailed, Body: json.RawMessage("1")}
	if err := s.Write(job); err != nil {
		t.Fatalf("projection storage blocked the envelope write: %v", err)
	}
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady); len(page.Runs) != 1 || page.Runs[0].State != StateFailed {
		t.Fatalf("in-memory recovery: %+v", page)
	}
	closeSummaryStore(t, s)
	if line := logs.logLine(t, "dag summary refresh"); line["save_error"] == nil {
		t.Fatalf("missing snapshot write failure: %v", line)
	}

	s, _, logs = activeSetStore(t, files)
	if page := waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady); len(page.Runs) != 1 || page.Runs[0].State != StateFailed {
		t.Fatalf("restart accepted stale snapshot: %+v", page)
	}
	closeSummaryStore(t, s)
	if line := logs.logLine(t, "dag summary refresh"); line["cause"] != "projection_inventory_changed" {
		t.Fatalf("missing stale snapshot cause: %v", line)
	}

	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
	s, _, logs = activeSetStore(t, files)
	waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady)
	closeSummaryStore(t, s)
	if line := logs.logLine(t, "dag summary refresh"); line["legacy_marker_remove_error"] == nil {
		t.Fatalf("missing legacy marker removal failure: %v", line)
	}
	s, _, logs = activeSetStore(t, files)
	waitDAGSummary(t, s, projectSummaryJob, DAGSummaryReady)
	closeSummaryStore(t, s)
	if line := logs.logLine(t, "dag summary refresh"); line["source"] != "disk" {
		t.Fatalf("matching v2 snapshot was rejected by leftover legacy marker: %v", line)
	}
}
