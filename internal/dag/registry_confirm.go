package dag

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The registry is first filled from the runs the saved active set names (jobfiles.ListKindFast), without waiting
// for the full jobs index, which at the 2026-11-24 16:32 boot took 7.7 s and kept every DAG query waiting. The
// index builds in the background anyway (boot starts it once the window is published); the load registers
// confirmRunsAgainstIndex to run right after that build, off every caller's path. It adds any run the fast read
// missed (a run file the saved set did not know of) and says what it found either way.

// confirmRunsAgainstIndex runs once the full index exists, after the registry was published from a fast read.
// served is the run ids that read loaded; loadStarted is when that load began.
func (s *Store) confirmRunsAgainstIndex(served map[string]struct{}, loadStarted time.Time) {
	waited := time.Now()
	jobs, err := s.jobs()
	if err != nil {
		s.log.Warn("dag runs could not be confirmed against the index", "module", "dag", "rows", len(served), "cause", diagnosticCause(err),
			"effect", "the runs loaded from the saved set stay; a run the set did not know of would be missing until restart")
		return
	}
	missing, indexed, err := jobs.ConfirmAgainstIndex(kindDAG, served)
	if err != nil {
		s.log.Warn("dag runs could not be confirmed against the index", "module", "dag", "rows", len(served), "cause", diagnosticCause(err),
			"effect", "the runs loaded from the saved set stay; a run the set did not know of would be missing until restart")
		return
	}
	var notices []func()
	staged := make(map[seam.OpaqueID]*runDoc, len(missing))
	for _, job := range missing {
		if run, ok := s.stageLoadedRun(job, &notices); ok {
			staged[run.RunID] = run
		}
	}
	added := 0
	s.mu.Lock()
	for id, run := range staged {
		if _, have := s.reg.runs[id]; have || s.reg.dropped[id] {
			continue // written or removed since the index was read: the registry is the truth
		}
		s.putRunLocked(id, run)
		added++
	}
	rows := len(s.reg.runs)
	s.mu.Unlock()
	flushRunNotices(&notices)
	level := s.log.Info
	if added > 0 {
		level = s.log.Warn
	}
	level("dag runs confirmed against the index", "module", "dag", "receipt", true, "rows_served", len(served), "index_runs", indexed,
		"missing", len(missing), "added", added, "rows", rows, "wait_ms", time.Since(waited).Milliseconds(),
		"since_load_ms", time.Since(loadStarted).Milliseconds(),
		"effect", confirmEffect(added))
	if added > 0 {
		jobs.SidecarChanged(kindDAG) // push: the DAG views read again and show the added runs
	}
}

func confirmEffect(added int) string {
	if added == 0 {
		return "the index held no run the fast read had missed"
	}
	return "runs the fast read missed are in the registry now; open DAG views were told to read again"
}
