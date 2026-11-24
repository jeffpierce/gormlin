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
	first := readyRunSummary(t, s, 0)
	if len(first.Runs) != 32 || first.Runs[0].Sequence != 33 || !first.HasMore || first.NextBeforeSequence != 2 {
		t.Fatalf("first page: %+v", first)
	}
	if counts := first.Runs[0].Progress; counts == nil || counts.Total != 1 || counts.Pending != 1 {
		t.Fatalf("progress was not derived from the run: %+v", counts)
	}
	next := readyRunSummary(t, s, first.NextBeforeSequence)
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
	updated := readyRunSummary(t, &Store{homes: &homes.Homes{Jobs: h.Jobs}}, 0).Runs[0]
	if updated.Progress.Completed != 1 || updated.Progress.Pending != 0 || updated.Revision != run.Revision || s.reg.loaded {
		t.Fatalf("committed summary should be independent of the registry: %+v", updated)
	}
}

func readyRunSummary(t *testing.T, s *Store, before int64) jobfiles.DAGSummaryPage {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		page, err := s.QueryRunSummaries(context.Background(), before)
		if err != nil {
			t.Fatal(err)
		}
		if page.State == jobfiles.DAGSummaryReady {
			return page
		}
		if page.HasMore || page.NextBeforeSequence != 0 || len(page.Runs) != 0 || time.Now().After(deadline) {
			t.Fatalf("summary did not settle cleanly: %+v", page)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
