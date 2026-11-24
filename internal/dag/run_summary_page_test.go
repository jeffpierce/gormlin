package dag

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRunSummaryPagesUseCommittedRunProgressAndExclusiveSequence(t *testing.T) {
	h, run := newPinnedCreateFixture(t)
	t.Cleanup(func() { _ = h.Close() })
	s := &Store{homes: h}
	for sequence := int64(1); sequence <= 33; sequence++ {
		run.Sequence = sequence
		run.RunID = seam.OpaqueID(fmt.Sprintf("run-%d", sequence))
		var notices []func()
		err := s.persistDeferred(run, &notices)
		flushRunNotices(&notices)
		if err != nil {
			t.Fatal(err)
		}
	}
	first := readyRunSummary(t, s, 0, "")
	if len(first.Runs) != 32 || first.Runs[0].Sequence != 33 || !first.HasMore || first.NextBeforeSequence != 2 || first.NextBeforeRunID != "run-2" {
		t.Fatalf("first page: %+v", first)
	}
	if counts := first.Runs[0].Progress; counts == nil || counts.Total != 1 || counts.Pending != 1 {
		t.Fatalf("progress was not derived from the run: %+v", counts)
	}
	next := readyRunSummary(t, s, first.NextBeforeSequence, first.NextBeforeRunID)
	if len(next.Runs) != 1 || next.Runs[0].Sequence != 1 || next.HasMore || next.NextBeforeSequence != 0 {
		t.Fatalf("second page: %+v", next)
	}
	var notices []func()
	run.Tasks[0].State = "completed"
	run.State = "completed"
	run.Revision++
	err := s.persistDeferred(run, &notices)
	flushRunNotices(&notices)
	if err != nil {
		t.Fatal(err)
	}
	updated := readyRunSummary(t, &Store{homes: &homes.Homes{Jobs: h.Jobs}}, 0, "").Runs[0]
	if updated.Progress.Completed != 1 || updated.Progress.Pending != 0 || updated.Revision != run.Revision || s.reg.loaded {
		t.Fatalf("committed summary should be independent of the registry: %+v", updated)
	}
}

func TestRunSummaryPagesContinueThroughRestoredSequenceTie(t *testing.T) {
	h, run := newPinnedCreateFixture(t)
	t.Cleanup(func() { _ = h.Close() })
	s := &Store{homes: h}
	run.Sequence, run.State = 1, "completed"
	for i := 0; i < 33; i++ {
		run.RunID = seam.OpaqueID(fmt.Sprintf("tie-%02d", i))
		var notices []func()
		err := s.persistDeferred(run, &notices)
		flushRunNotices(&notices)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := h.Jobs.Archive(string(run.RunID)); err != nil {
				t.Fatal(err)
			}
		}
	}
	readyRunSummary(t, s, 0, "")
	if err := h.Jobs.Unarchive("tie-00"); err != nil {
		t.Fatal(err)
	}
	first := readyRunSummary(t, s, 0, "")
	if !first.HasMore || first.NextBeforeSequence != 1 || first.NextBeforeRunID != "tie-01" || len(first.Runs) != 32 {
		t.Fatalf("first page: %+v", first)
	}
	for i, row := range first.Runs {
		if want := seam.OpaqueID(fmt.Sprintf("tie-%02d", 32-i)); row.RunID != want || row.Sequence != 1 {
			t.Fatalf("row %d: want %s at sequence 1, got %+v", i, want, row)
		}
	}
	next := readyRunSummary(t, s, first.NextBeforeSequence, first.NextBeforeRunID)
	if len(next.Runs) != 1 || next.Runs[0].RunID != "tie-00" || next.HasMore {
		t.Fatalf("continuation: %+v", next)
	}
	withoutTie := readyRunSummary(t, s, 1, "")
	if len(withoutTie.Runs) != 0 || withoutTie.HasMore {
		t.Fatalf("exclusive numeric boundary: %+v", withoutTie)
	}
}

func readyRunSummary(t *testing.T, s *Store, before int64, beforeRunID seam.OpaqueID) jobfiles.DAGSummaryPage {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		page, err := s.QueryRunSummaries(context.Background(), before, beforeRunID)
		if err != nil {
			t.Fatal(err)
		}
		if page.State == jobfiles.DAGSummaryReady {
			return page
		}
		if page.HasMore || page.NextBeforeSequence != 0 || page.NextBeforeRunID != "" || len(page.Runs) != 0 || time.Now().After(deadline) {
			t.Fatalf("summary did not settle cleanly: %+v", page)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
